package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/logger"
	"github.com/gofiber/fiber/v2/middleware/recover"
	_ "github.com/lib/pq"
)

type HealthResponse struct {
	Status    string            `json:"status"`
	Timestamp string            `json:"timestamp"`
	Services  map[string]string `json:"services"`
}

type EmbedRequest struct {
	Text  string `json:"text"`
	Store bool   `json:"store"` // if true, persist text + vector to DB
}

type EmbedResponse struct {
	Text       string    `json:"text"`
	Vector     []float32 `json:"vector"`
	Dimensions int       `json:"dimensions"`
	Model      string    `json:"model"`
	Stored     bool      `json:"stored,omitempty"`
}

type AskRequest struct {
	Question string `json:"question"`
	TopK     int    `json:"top_k"` // number of context docs to retrieve (default 5)
}

type AskResponse struct {
	Question string   `json:"question"`
	Answer   string   `json:"answer"`
	Sources  []string `json:"sources"`
	Model    string   `json:"model"`
}

var db *sql.DB

func main() {
	// Connect to PostgreSQL
	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		getEnv("DB_HOST", "localhost"),
		getEnv("DB_PORT", "5432"),
		getEnv("DB_USER", "raguser"),
		getEnv("DB_PASSWORD", "ragpass"),
		getEnv("DB_NAME", "ragdb"),
	)

	var err error
	for i := 0; i < 10; i++ {
		db, err = sql.Open("postgres", dsn)
		if err == nil {
			// Connection pool tuning
			db.SetMaxOpenConns(10)
			db.SetMaxIdleConns(5)
			if pingErr := db.Ping(); pingErr == nil {
				break
			}
		}
		log.Printf("Waiting for database... attempt %d/10", i+1)
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer db.Close()
	log.Println("Connected to PostgreSQL with pgvector")

	// Initialize Fiber
	app := fiber.New(fiber.Config{
		AppName: "RAG Genshin API v1.0",
	})

	app.Use(logger.New())
	app.Use(recover.New())

	// Routes
	app.Get("/health", healthHandler)
	app.Get("/health/db", dbHealthHandler)
	app.Post("/embed", embedHandler)
	app.Post("/ask", askHandler)

	port := getEnv("PORT", "3000")
	log.Printf("API listening on :%s", port)
	log.Fatal(app.Listen(":" + port))
}

func healthHandler(c *fiber.Ctx) error {
	return c.JSON(HealthResponse{
		Status:    "ok",
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Services: map[string]string{
			"api": "ok",
		},
	})
}

func dbHealthHandler(c *fiber.Ctx) error {
	dbStatus := "ok"
	vectorStatus := "ok"

	if err := db.Ping(); err != nil {
		dbStatus = fmt.Sprintf("error: %v", err)
	}

	// Check pgvector extension
	var extName string
	err := db.QueryRow("SELECT extname FROM pg_extension WHERE extname = 'vector'").Scan(&extName)
	if err != nil || extName != "vector" {
		vectorStatus = "not installed"
	}

	status := "ok"
	if dbStatus != "ok" {
		status = "degraded"
	}

	httpStatus := fiber.StatusOK
	if status != "ok" {
		httpStatus = fiber.StatusServiceUnavailable
	}

	return c.Status(httpStatus).JSON(HealthResponse{
		Status:    status,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Services: map[string]string{
			"postgres": dbStatus,
			"pgvector": vectorStatus,
		},
	})
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// textToVector calls the Ollama embeddings API and returns a float32 slice.
// Defaults: host=http://localhost:11434, model=nomic-embed-text (768 dims).
// Override via OLLAMA_HOST and OLLAMA_MODEL env variables.
func textToVector(text string) ([]float32, string, error) {
	host := getEnv("OLLAMA_HOST", "http://localhost:11434")
	model := getEnv("OLLAMA_MODEL", "nomic-embed-text")

	body, _ := json.Marshal(map[string]string{
		"model":  model,
		"prompt": text,
	})

	resp, err := http.Post(host+"/api/embeddings", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, model, fmt.Errorf("ollama request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, model, fmt.Errorf("ollama error %d: %s", resp.StatusCode, string(b))
	}

	var result struct {
		Embedding []float32 `json:"embedding"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, model, fmt.Errorf("ollama decode error: %w", err)
	}
	if len(result.Embedding) == 0 {
		return nil, model, fmt.Errorf("ollama returned empty embedding")
	}

	return result.Embedding, model, nil
}

// vectorToSQL formats a float32 slice as a pgvector literal, e.g. '[0.1,0.2,...]'
func vectorToSQL(v []float32) string {
	parts := make([]string, len(v))
	for i, f := range v {
		parts[i] = fmt.Sprintf("%g", f)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// storeEmbedding persists text and its vector embedding into the
// embeddings table (created by db/init.sql).
func storeEmbedding(text string, vector []float32) error {
	_, err := db.Exec(
		`INSERT INTO embeddings (content, embedding) VALUES ($1, $2::vector)`,
		text, vectorToSQL(vector),
	)
	return err
}

// semanticSearch converts query text to a vector and finds the top-k
// most similar documents in the embeddings table using cosine distance.
// Uses HNSW index; ef_search tunes recall vs speed (env HNSW_EF_SEARCH, default 40).
func semanticSearch(queryVec []float32, topK int) ([]string, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	efSearch := getEnv("HNSW_EF_SEARCH", "40")
	if _, err := tx.Exec("SET LOCAL hnsw.ef_search = " + efSearch); err != nil {
		log.Printf("warn: set hnsw.ef_search: %v", err)
	}

	rows, err := tx.Query(
		`SELECT content FROM embeddings ORDER BY embedding <=> $1::vector LIMIT $2`,
		vectorToSQL(queryVec), topK,
	)
	if err != nil {
		return nil, fmt.Errorf("similarity search failed: %w", err)
	}
	defer rows.Close()

	var docs []string
	for rows.Next() {
		var content string
		if err := rows.Scan(&content); err != nil {
			return nil, err
		}
		docs = append(docs, content)
	}
	return docs, rows.Err()
}

// askLLM sends a RAG prompt (question + retrieved context) to Ollama
// and returns the generated answer.
// Model is controlled by OLLAMA_LLM_MODEL env var (default: llama3.2:1b).
func askLLM(question string, contextDocs []string) (string, string, error) {
	host := getEnv("OLLAMA_HOST", "http://localhost:11434")
	model := getEnv("OLLAMA_LLM_MODEL", "llama3.2:1b")

	context := strings.Join(contextDocs, "\n\n---\n\n")
	prompt := fmt.Sprintf(
		"You are a helpful assistant. Use only the context below to answer the question.\n"+
			"Always respond in English.\n"+
			"If the answer is not in the context, say that you don't have information about that in the same language as the question.\n\n"+
			"Context:\n%s\n\nQuestion: %s\nAnswer:",
		context, question,
	)

	body, _ := json.Marshal(map[string]interface{}{
		"model":  model,
		"prompt": prompt,
		"stream": false,
	})

	resp, err := http.Post(host+"/api/generate", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", model, fmt.Errorf("ollama LLM request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", model, fmt.Errorf("ollama LLM error %d: %s", resp.StatusCode, string(b))
	}

	var result struct {
		Response string `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", model, fmt.Errorf("ollama LLM decode error: %w", err)
	}

	return strings.TrimSpace(result.Response), model, nil
}

func askHandler(c *fiber.Ctx) error {
	var req AskRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	if strings.TrimSpace(req.Question) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "question must not be empty"})
	}
	if req.TopK <= 0 {
		req.TopK = 5
	}

	// Step 1: embed the question
	queryVec, _, err := textToVector(req.Question)
	if err != nil {
		log.Printf("askHandler embed: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	// Step 2: retrieve relevant docs from pgvector
	docs, err := semanticSearch(queryVec, req.TopK)
	if err != nil {
		log.Printf("askHandler search: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if len(docs) == 0 {
		return c.JSON(AskResponse{
			Question: req.Question,
			Answer:   "I don't have information about that.",
			Sources:  []string{},
		})
	}

	// Step 3: ask the LLM with context
	answer, model, err := askLLM(req.Question, docs)
	if err != nil {
		log.Printf("askHandler llm: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(AskResponse{
		Question: req.Question,
		Answer:   answer,
		Sources:  docs,
		Model:    model,
	})
}

func embedHandler(c *fiber.Ctx) error {
	var req EmbedRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	if strings.TrimSpace(req.Text) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "text must not be empty"})
	}

	vector, model, err := textToVector(req.Text)
	if err != nil {
		log.Printf("embedHandler: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	stored := false
	if req.Store {
		if err := storeEmbedding(req.Text, vector); err != nil {
			log.Printf("embedHandler: store failed: %v", err)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": fmt.Sprintf("store failed: %v", err)})
		}
		stored = true
	}

	return c.JSON(EmbedResponse{
		Text:       req.Text,
		Vector:     vector,
		Dimensions: len(vector),
		Model:      model,
		Stored:     stored,
	})
}

-- Enable pgvector extension
CREATE EXTENSION IF NOT EXISTS vector;

-- Example: embeddings table for RAG
-- Default model: nomic-embed-text via Ollama (768 dims)
-- Change vector(768) to match your model: mxbai-embed-large=1024, OpenAI text-embedding-3-small=1536
CREATE TABLE IF NOT EXISTS embeddings (
    id          BIGSERIAL PRIMARY KEY,
    content     TEXT        NOT NULL,
    metadata    JSONB,
    embedding   vector(768),
    created_at  TIMESTAMPTZ DEFAULT NOW()
);

-- IVFFlat needs rows >= lists*39 to be efficient.
-- HNSW works well at any dataset size with better recall and lower latency.
CREATE INDEX IF NOT EXISTS embeddings_embedding_idx
    ON embeddings USING hnsw (embedding vector_cosine_ops)
    WITH (m = 16, ef_construction = 64);

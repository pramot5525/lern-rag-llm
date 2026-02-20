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

	_ "github.com/lib/pq"
)

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// Genshin Impact seed data (English)
var genshinData = []string{
	// ── Characters ──
	"Kamisato Ayaka is a 5-star Cryo Sword character from Inazuma. She is the daughter of the Kamisato Clan. Her Alternate Sprint lets her dash with ice, granting temporary Cryo Infusion on exit.",
	"Hu Tao is a 5-star Pyro Polearm character from Liyue. She is the 77th Director of the Wangsheng Funeral Parlor. Her Elemental Skill converts damage to Pyro and boosts ATK based on Max HP.",
	"Zhongli is a 5-star Geo Polearm character from Liyue. He is the former Geo Archon known as Morax or Rex Lapis. His Elemental Burst creates a Petrification that immobilizes enemies.",
	"Raiden Shogun is a 5-star Electro Polearm character from Inazuma. She is the Electro Archon whose real name is Ei. Her Elemental Burst enters Baleful Omen state and boosts party damage.",
	"Yelan is a 5-star Hydro Bow character from Liyue who works for the Ministry of Civil Affairs. Her Elemental Burst creates a Lifeline that passes through enemies dealing Hydro DMG.",
	"Xiao is a 5-star Anemo Polearm character from Liyue. He is a Yaksha guardian known as Alatus. His Elemental Burst (Bane of All Evil) enhances jumping and converts damage to Anemo.",
	"Kaedehara Kazuha is a 5-star Anemo Sword character from Inazuma, a wandering samurai. His passive A Thousand Floating Dreams grants team Elemental DMG Bonus based on his Elemental Mastery.",
	"Navia is a 5-star Geo Claymore character from Fontaine, leader of Spina di Rosula. Her Elemental Skill fires Soulseeker Shells that are charged by enemies being hit by Crystallize reactions.",
	"Furina is a 5-star Hydro Sword character from Fontaine and the Hydro Archon. She has two modes: Ousia and Pneuma. Her Elemental Burst Let the People Rejoice buffs damage based on HP lost and gained by the team.",
	"Clorinde is a 5-star Electro Sword character from Fontaine and Champion Duelist. Her Elemental Skill activates Hunter's Vigil Mode, replacing Normal Attacks with Slithering Dominator.",
	"Neuvillette is a 5-star Hydro Catalyst character from Fontaine. He is the Iudex and has unique Charged Attacks that deal massive Hydro DMG based on HP. Pairs very well with Furina.",
	"Bennett is a 4-star Pyro Sword character. His Elemental Burst creates a Fantastic Voyage field that heals and buffs ATK for characters inside it. He is used in nearly every team composition.",
	"Xingqiu is a 4-star Hydro Sword character from Liyue. His Elemental Burst creates Rain Swords that apply Hydro off-field repeatedly, enabling Vaporize reactions for Pyro DPS characters.",
	"Nahida is a 5-star Dendro Catalyst character from Sumeru. She is the Dendro Archon, Lesser Lord Kusanali. Her Elemental Skill links enemies together, spreading Dendro and buffing Elemental Mastery for the team.",

	// ── Elements & Reactions ──
	"Vaporize is an elemental reaction between Pyro and Hydro. Pyro hitting Hydro deals 1.5x damage multiplier; Hydro hitting Pyro deals 2.0x. It is one of the highest damage reactions in the game.",
	"Melt is an elemental reaction between Pyro and Cryo. Pyro on Cryo gives a 2.0x multiplier; Cryo on Pyro gives 1.5x. Recommended for Hu Tao and Ganyu builds.",
	"Freeze is a reaction between Cryo and Hydro that immobilizes enemies temporarily. Popular in Ayaka Freeze teams with Kokomi or Mona as the Hydro applicator.",
	"Quicken is a reaction between Electro and Dendro that applies a Quicken aura. Follow-up Electro triggers Aggravate and Dendro triggers Spread, both scaling with Elemental Mastery.",
	"Swirl is an Anemo reaction with Pyro, Hydro, Cryo, or Electro that spreads the element to nearby enemies. Kazuha and Sucrose are the best Swirl enablers due to their high EM scaling.",
	"Crystallize is a Geo reaction with Pyro, Hydro, Cryo, or Electro that creates a Shard pickup, granting an Elemental Shield against that element.",
	"Bloom is a reaction between Hydro and Dendro that creates Dendro Cores which explode after a delay. Hyperbloom transforms cores into homing projectiles when triggered by Electro.",

	// ── Regions ──
	"Mondstadt is the City of Wind governed by the Knights of Favonius. Its Archon is Barbatos (Venti), the Anemo God of Freedom. Notable local materials: Dandelion Seed, Cecilia, and Windwheel Aster.",
	"Liyue is a wealthy harbor city governed by the Liyue Qixing. The former Archon was Morax (Rex Lapis / Zhongli), the Geo God of Contracts. Key ascension materials: Cor Lapis, Glaze Lily, and Noctilucous Jade.",
	"Inazuma is a nation of thunder governed by Raiden Shogun, the Electro Archon of Eternity. It once enforced a strict Sakoku Decree. Notable materials: Naku Weed, Sea Ganoderma, and Onikabuto.",
	"Sumeru is the nation of wisdom and rainforests, governed by Dendro Archon Nahida (Lesser Lord Kusanali). It introduced the Dendro element fully to Genshin Impact. Key materials: Nilotpala Lotus and Henna Berry.",
	"Fontaine is the nation of justice governed by Hydro Archon Furina (Focalors). It is known for its legal system and industry. Notable materials: Romaritime Flower and Beryl Conch.",
	"Natlan is the nation of war and fire governed by Pyro Archon Mavuika. Its tribes have a connection to Phlogiston energy. Notable material: Saurian Claw Succulent.",

	// ── Game Systems ──
	"Spiral Abyss is the main endgame content in Genshin Impact, consisting of 12 floors. Floors 9-12 reset every 1st and 16th of the month. Players need 2 teams of 4 characters and earn up to 600 Primogems per half-cycle.",
	"Primogem is the premium currency of Genshin Impact used to purchase Intertwined Fate or Acquaint Fate for wishes. 160 Primogems equal 1 Fate. You need 1600 Primogems to guarantee a 5-star in a character banner.",
	"Elemental Mastery (EM) is a stat that boosts transformative reaction damage such as Vaporize, Melt, and Quicken. Characters like Kazuha, Sucrose, and Nahida scale heavily with EM.",
	"Original Resin is the stamina system of Genshin Impact used to claim rewards from Domains, Bosses, and Ley Lines. Max 200 units, regenerating 1 unit every 8 minutes. Fragile or Condensed Resin can save time.",
	"Artifacts are the primary equipment system in Genshin Impact. Each character equips 5 pieces: Flower, Feather, Sands, Goblet, and Circlet. 5-star artifacts have up to 4 substats; CRIT Rate, CRIT DMG, ATK%, and Energy Recharge are the most valuable.",
	"Constellations are character upgrade nodes unlocked by pulling duplicates. Each character has C1 to C6. Some 5-star characters have significant power spikes at C2 or C6, such as Hu Tao C1 reducing Charged Attack stamina cost.",
	"Talents are character skills divided into Normal Attack, Elemental Skill, and Elemental Burst. Each is upgraded using Talent Level-Up Materials from weekly Domains. Max talent level is 10 (13 with a Crown of Insight).",

	// ── Weapons ──
	"Staff of Homa is a 5-star Polearm with CRIT DMG substat. Its passive increases HP by 20% and adds ATK based on 0.8% of Max HP, rising to 1.8% when below 50% HP. Best in slot for Hu Tao.",
	"Mistsplitter Reforged is a 5-star Sword with CRIT DMG substat. Its passive Mistsplitter's Edge boosts Elemental DMG Bonus by 12% and builds stacks for additional Elemental DMG. Best in slot for Ayaka.",
	"Freedom-Sworn is a 5-star Sword with Elemental Mastery substat. Its passive Millennial Movement boosts EM and grants team buffs of 20% ATK and 16% Normal/Charged/Plunging DMG on reaction trigger. Best for Kazuha.",
	"Engulfing Lightning is a 5-star Polearm with Energy Recharge substat. Its passive increases ATK by 28% of ER above 100%. It is the best weapon for Raiden Shogun.",
	"Wolf's Gravestone is a 5-star Claymore with ATK% substat. When the wielder's HP drops below 30%, it boosts all party members' ATK by 40% for 12 seconds. Widely used on Diluc and other Claymore DPS.",

	// ── Team Compositions ──
	"Ayaka Freeze Team: Ayaka (Main DPS), Shenhe (Cryo Buffer), Kokomi or Mona (Hydro), Kazuha or Venti (Anemo Support). Uses Hydro + Cryo to Freeze enemies and Shenhe to shred Cryo RES.",
	"Hu Tao Vaporize Team: Hu Tao (Main DPS), Xingqiu or Yelan (Hydro Off-field), Albedo or Zhongli (Shield/Sub DPS), Kazuha or Sucrose (EM Share). Goal is to Vaporize every Hu Tao hit for 2x damage.",
	"Raiden National Team: Raiden Shogun (Burst DPS), Xiangling (Sub DPS), Xingqiu (Hydro Support), Bennett (Healer/Buffer). One of the strongest and most resource-efficient teams in the game.",
	"Neuvillette Hypercarry Team: Neuvillette (Main DPS), Furina (Support), Nahida or Baizhu (Healer/Buffer), Kazuha or Jean (Anemo Support). Uses HP Fluctuation from Furina to maximize Neuvillette Charged Attack damage.",
	"Nahida Hyperbloom Team: Nahida (Dendro), Raiden Shogun or Fischl (Electro), Yelan or Xingqiu (Hydro), Bennett or Kokomi (Flex). Bloom cores are converted to homing Hyperbloom missiles by Electro for massive AoE damage.",
}

func textToVector(host, model, text string) ([]float32, error) {
	body, _ := json.Marshal(map[string]string{
		"model":  model,
		"prompt": text,
	})

	resp, err := http.Post(host+"/api/embeddings", "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("ollama request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("ollama error %d: %s", resp.StatusCode, string(b))
	}

	var result struct {
		Embedding []float32 `json:"embedding"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode error: %w", err)
	}
	return result.Embedding, nil
}

func vectorToSQL(v []float32) string {
	parts := make([]string, len(v))
	for i, f := range v {
		parts[i] = fmt.Sprintf("%g", f)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func main() {
	ollamaHost := getEnv("OLLAMA_HOST", "http://localhost:11434")
	embedModel := getEnv("OLLAMA_MODEL", "nomic-embed-text")

	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		getEnv("DB_HOST", "localhost"),
		getEnv("DB_PORT", "5432"),
		getEnv("DB_USER", "raguser"),
		getEnv("DB_PASSWORD", "ragpass"),
		getEnv("DB_NAME", "ragdb"),
	)

	db, err := sql.Open("postgres", dsn)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer db.Close()

	if err := db.Ping(); err != nil {
		log.Fatalf("ping db: %v", err)
	}
	log.Println("Connected to PostgreSQL")

	// Optional: clear existing seed data
	if os.Getenv("SEED_CLEAR") == "1" {
		if _, err := db.Exec(`DELETE FROM embeddings WHERE metadata->>'source' = 'genshin_seed'`); err != nil {
			log.Printf("warn: clear failed: %v", err)
		} else {
			log.Println("Cleared existing seed data")
		}
	}

	log.Printf("Seeding %d entries using model %s...\n", len(genshinData), embedModel)

	success, skipped := 0, 0
	for i, text := range genshinData {
		// Check duplicate
		var exists bool
		_ = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM embeddings WHERE content = $1)`, text).Scan(&exists)
		if exists {
			log.Printf("[%d/%d] SKIP (duplicate): %.50s...", i+1, len(genshinData), text)
			skipped++
			continue
		}

		vec, err := textToVector(ollamaHost, embedModel, text)
		if err != nil {
			log.Printf("[%d/%d] ERROR embed: %v", i+1, len(genshinData), err)
			continue
		}

		_, err = db.Exec(
			`INSERT INTO embeddings (content, embedding, metadata) VALUES ($1, $2::vector, $3)`,
			text,
			vectorToSQL(vec),
			`{"source":"genshin_seed"}`,
		)
		if err != nil {
			log.Printf("[%d/%d] ERROR insert: %v", i+1, len(genshinData), err)
			continue
		}

		log.Printf("[%d/%d] OK: %.60s...", i+1, len(genshinData), text)
		success++
	}

	log.Printf("\nDone: %d inserted, %d skipped (duplicate), %d total", success, skipped, len(genshinData))
}

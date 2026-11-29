package api

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"mobility_processor/internal/sptrans"
	cache "mobility_processor/internal/valkey_cache"
)

type syncedLine struct {
	sptrans.RawLine
	sptrans.LinePresentation
	Code      string `json:"code"`
	SptransID int    `json:"sptrans_id"`
}

func (h *Handler) Sync(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Terms []string `json:"terms"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Terms) == 0 {
		jsonError(w, "campo 'terms' obrigatório", http.StatusBadRequest)
		return
	}

	if err := h.sptrans.Authenticate(); err != nil {
		log.Printf("[Sync] auth falhou: %v", err)
		jsonError(w, "falha na autenticação com SPTrans", http.StatusBadGateway)
		return
	}

	var (
		mu    sync.Mutex
		lines = []syncedLine{}
	)

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	_ = h.sptrans.SyncLines(body.Terms, 10, func(line sptrans.RawLine) error {
		if h.lines != nil {
			if err := h.lines.UpsertFromSPTrans(ctx, line); err != nil {
				return err
			}
		}

		payload := cache.NewCachedLine(line, time.Now())
		if h.cache != nil {
			go func() {
				bgCtx := context.Background()
				_ = h.cache.SetJSON(bgCtx, cache.KeyLineByID(line.CL), payload, cache.TTLLines)
				_ = h.cache.SetJSON(bgCtx, cache.KeyLineByCode(payload.Code, line.SL), line.CL, cache.TTLLines)
			}()
		}

		mu.Lock()
		lines = append(lines, syncedLine{
			RawLine: line, LinePresentation: payload.LinePresentation, Code: payload.Code, SptransID: payload.SptransID,
		})
		mu.Unlock()

		return nil
	})

	jsonOK(w, map[string]any{"lines": lines})
}

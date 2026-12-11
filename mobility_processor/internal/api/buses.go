package api

import (
	"net/http"
	"strconv"

	"mobility_processor/internal/sptrans"
	cache "mobility_processor/internal/valkey_cache"
)

// GET /buses/{sptrans_id}
func (h *Handler) BusPositions(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("sptrans_id"))
	if err != nil || id <= 0 {
		jsonError(w, "sptrans_id inválido", http.StatusBadRequest)
		return
	}

	if h.positionDemand == nil || h.positionSnapshots == nil {
		jsonError(w, "serviço de posições indisponível", http.StatusServiceUnavailable)
		return
	}

	if h.predictionDemand != nil {
		h.predictionDemand.RecordDemand(id)
	}

	accepted := h.positionDemand.RecordDemand(id)

	var snapshot []cache.CachedBusPosition

	found, err := h.positionSnapshots.GetJSON(r.Context(), cache.KeyBusesForLine(id), &snapshot)
	if err != nil {
		jsonError(w, "falha ao consultar posições", http.StatusServiceUnavailable)
		return
	}

	if found && snapshot != nil {
		positions := make([]sptrans.BusPosition, 0, len(snapshot))

		for _, p := range snapshot {
			positions = append(positions, sptrans.BusPosition{Prefix: p.Prefix, Accessible: p.Accessible, CapturedAt: p.CapturedAt, Latitude: p.Lat, Longitude: p.Lng})
		}

		jsonOK(w, map[string]any{"buses": positions})
		return
	}

	if !accepted {
		jsonError(w, "capacidade de atualização atingida", http.StatusServiceUnavailable)
		return
	}

	w.Header().Set("Retry-After", "2")
	jsonError(w, "posições em atualização", http.StatusServiceUnavailable)
}

func busSnapshot(positions []sptrans.BusPosition) []cache.CachedBusPosition {
	snapshot := make([]cache.CachedBusPosition, 0, len(positions))

	for _, p := range positions {
		snapshot = append(snapshot, cache.CachedBusPosition{Prefix: p.Prefix, Accessible: p.Accessible, CapturedAt: p.CapturedAt, Lat: p.Latitude, Lng: p.Longitude})
	}

	return snapshot
}

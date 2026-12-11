package middleware

import (
	"database/sql"
	"log/slog"

	"go.laravel.com/db"
	"go.laravel.com/web"

	"app/services"
	"app/support/stopprofile"
)

type StopProgressProfile struct{}

func (StopProgressProfile) Handle(r *web.Request, next web.Next) *web.Response {
	if !services.From(r).StopProgressProfiling {
		return next(r)
	}
	ctx, profile := stopprofile.Start(r.Context())
	pool := db.From(r).Pool()
	before := poolStats(pool)
	finish := profile.Time("handler_total")
	response := next(r.WithContext(ctx))
	finish()
	after := poolStats(pool)
	profile.Count("response_bytes", len(response.Body))
	lineID, _ := r.PathInt("id")
	slog.InfoContext(r, "stop progress profile",
		"request_id", r.ID(), "line_id", lineID, "route", r.Route().URI,
		"ms", profile.Milliseconds, "counts", profile.Counts,
		"pool_max_open", after.MaxOpenConnections, "pool_in_use_start", before.InUse,
		"pool_in_use_end", after.InUse, "pool_idle_end", after.Idle,
		"pool_wait_count_delta", after.WaitCount-before.WaitCount,
		"pool_wait_ms_delta", stopprofile.Milliseconds(after.WaitDuration-before.WaitDuration),
		"pool_max_idle_closed_delta", after.MaxIdleClosed-before.MaxIdleClosed,
		"pool_idle_time_closed_delta", after.MaxIdleTimeClosed-before.MaxIdleTimeClosed,
		"pool_lifetime_closed_delta", after.MaxLifetimeClosed-before.MaxLifetimeClosed,
	)
	return response
}

func poolStats(pool *sql.DB) sql.DBStats {
	if pool != nil {
		return pool.Stats()
	}
	return sql.DBStats{}
}

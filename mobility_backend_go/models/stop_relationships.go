package models

import (
	"context"

	"go.laravel.com/db"
)

// PublishedTripStops follows the confirmed source reference from the legacy
// visible stop registry to published GTFS stop times.
func (stop BusStop) PublishedTripStops(ctx context.Context) ([]TripStop, error) {
	const query = `SELECT t.* FROM gtfs.active_stop_times t
		WHERE EXISTS (
			SELECT 1 FROM public.stop_source_references r
			JOIN public.bus_stops b ON b.id=r.stop_id
			WHERE b.id=? AND b.legacy_visible AND r.source_kind='gtfs' AND r.status='confirmed'
			  AND (r.feed_version_id,r.gtfs_stop_pk)=(t.feed_version_id,t.gtfs_stop_pk)
		) ORDER BY t.trip_id,t.stop_sequence`
	return db.From(ctx).Select[TripStop](ctx, query, stop.ID)
}

// CanonicalStop returns the legacy-visible stop only when the GTFS identity
// from this same feed has a confirmed reference to it.
func (stop TripStop) CanonicalStop(ctx context.Context) (*BusStop, error) {
	const query = `SELECT b.* FROM public.bus_stops b
		JOIN public.stop_source_references r ON r.stop_id=b.id
		WHERE r.feed_version_id=? AND r.gtfs_stop_pk=?
		  AND r.source_kind='gtfs' AND r.status='confirmed' AND b.legacy_visible`
	rows, err := db.From(ctx).Select[BusStop](ctx, query, stop.FeedVersionID, stop.GTFSStopPK)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

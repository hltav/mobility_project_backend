package matching

const StudioAdministrativeMethod = "gtfs_studio_admin_v1"

// ConfirmedMappingConflictSQL compares existing mapping m with requested identity x.
const ConfirmedMappingConflictSQL = `(
       (m.feed_version_id=x.feed_version_id AND m.pattern_id=x.pattern_id AND m.line_id<>x.line_id)
       OR (m.line_id=x.line_id AND (
         (m.feed_version_id=x.feed_version_id AND (m.route_id<>x.route_id OR
          (m.pattern_id IS NOT NULL AND m.pattern_id<>x.pattern_id) OR
          (m.gtfs_direction_id IS NOT NULL AND m.gtfs_direction_id IS DISTINCT FROM x.gtfs_direction_id) OR
          (m.pattern_id=x.pattern_id AND m.gtfs_direction_id IS DISTINCT FROM x.gtfs_direction_id)))
         OR (m.feed_version_id<>x.feed_version_id AND EXISTS (
           SELECT 1 FROM gtfs.active_journey_patterns ap
           WHERE ap.feed_version_id=m.feed_version_id AND ap.id=m.pattern_id AND ap.route_id=m.route_id
             AND ap.gtfs_direction_id IS NOT DISTINCT FROM m.gtfs_direction_id
         ))
       ))
     )`

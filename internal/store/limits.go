package store

// LimitHit is the last time a provider reported a usage or request limit, whether it stopped the
// turn or is still retrying.
type LimitHit struct {
	At   int64 // Unix nanoseconds
	Over bool  // a turn finished normally afterwards
}

// LimitHits returns the last limit hit of each provider that reported one.
func (s *Store) LimitHits() (map[string]LimitHit, error) {
	rows, err := s.db.Query(`SELECT h.provider,h.at,EXISTS(SELECT 1 FROM events e WHERE e.event_type='turn.completed' AND e.provider=h.provider AND e.hook_ts>h.at)
		FROM (SELECT provider,max(hook_ts) AS at FROM events
			WHERE event_type IN ('turn.failed','notification') AND json_valid(detail) AND json_extract(detail,'$.error')='rate_limit' GROUP BY provider) h`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]LimitHit{}
	for rows.Next() {
		var p string
		var h LimitHit
		if err := rows.Scan(&p, &h.At, &h.Over); err != nil {
			return nil, err
		}
		out[p] = h
	}
	return out, rows.Err()
}

package scheduler_k3s

// The upgrade-window-time-zone property is checked with time.LoadLocation,
// which reads the host's time zone database. Dokku does not depend on the
// tzdata package, so the database is embedded for hosts without it.
import _ "time/tzdata"

package workers

// Rating is recomputed on demand via POST /api/v1/contests/:key/rate
// (services.RatingService), not on a schedule: a contest is rated once, by a
// human, after results are final. Add a worker here only if that changes.

# Changelog

## 1.0.0

- Initial independent observatory for real JUDU Vilnius transport feeds.
- Header-driven GPS CSV parsing, coordinate normalization, temporal inference,
  duplicate detection and missing-data handling.
- Bounded static GTFS ZIP parsing, actual route and stop geometry, trip matching
  and conditional archive refresh.
- Distinct current observation and source availability indicators.
- Time-bounded SQLite aggregate history with deduplicated sample keys.
- Self-contained dark Bootstrap/Leaflet dashboard with interactive transport
  map, route activity, search, filters, history chart and JSON/CSV export.
- Loopback web service, example systemd deployment and Apache reverse proxy.
- Regression tests, provider attribution and documented freshness limitations.

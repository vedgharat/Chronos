# Optional local observability

Chronos logs request identifiers, route patterns, status and durations. Worker logs include job identity, attempt and error category. Credentials and raw evidence stay out of operational logs. `/healthz` reports HTTP process health. `/readyz` checks the database. `/metrics` exposes request and worker attempt histograms with bounded label sets.

With a local Prometheus installation, run the optional scraper on loopback. Update its target when the Chronos HTTP port changes.

```sh
prometheus --web.listen-address=127.0.0.1:9090 \
  --config.file=config/observability/prometheus.yaml \
  --storage.tsdb.path=.local/prometheus
```

Grafana OSS can load the provided configuration and its local Prometheus data source. Use a private installation data directory and set a generated initial administrator password through your local secret environment before starting Grafana. Set `GF_PATHS_PROVISIONING` to the absolute directory `config/observability/grafana/provisioning` and pass `--config config/observability/grafana/grafana.ini` to Grafana. Both services are optional. [Prometheus configuration](https://prometheus.io/docs/prometheus/latest/configuration/configuration/) · [Grafana provisioning](https://grafana.com/docs/grafana/latest/administration/provisioning/).

Query `histogram_quantile(0.95, sum by (le, route) (rate(chronos_http_request_seconds_bucket[5m])))` for route latency. Query `sum by (job, result) (increase(chronos_job_duration_seconds_count[5m]))` for durable worker attempts. Read artifacts and exports through the API for outcomes and investigation context.

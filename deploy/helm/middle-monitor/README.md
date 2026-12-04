# Middle Monitor Helm chart

Runs Middle Monitor on Kubernetes: the api, the ingestion receiver, the worker
(checks, alerting, retention) and the dashboard, behind one Ingress.

## Try it

PostgreSQL, Kafka and OpenSearch are bundled as single instances, so this is
enough on a cluster with an ingress controller and about 3 GB of free memory:

```bash
helm install mm oci://ghcr.io/middle-monitor/charts/middle-monitor \
  --set publicUrl=https://monitor.example.com \
  --set ingress.host=monitor.example.com \
  --set seedAdmin.email=you@example.com \
  --set seedAdmin.password='a strong password'
```

Open the public URL and sign in with the seed admin account.

## Production

Point the chart to databases you operate and turn the bundled ones off:

```yaml
postgresql:
  enabled: false
  external:
    host: postgres.internal
    existingSecret: middle-monitor-db   # key: password
opensearch:
  enabled: false
  externalUrl: https://opensearch.internal:9200
kafka:
  enabled: false
  externalBrokers: kafka-0.internal:9092,kafka-1.internal:9092
secrets:
  existingSecret: middle-monitor        # JWT_SECRET, CREDENTIALS_ENCRYPTION_KEY, SEED_ADMIN_PASSWORD, SMTP_PASS
ingress:
  className: nginx
  host: monitor.example.com
  tls:
    - secretName: monitor-tls
      hosts: [monitor.example.com]
```

## Scaling

| Component | Replicas | Notes |
|-----------|----------|-------|
| api | `api.replicaCount` | Migrations take a database lock, so replicas can start together. Login rate limits are counted per replica. |
| receiver | `receiver.replicaCount` | Stateless: it writes to Kafka. |
| worker | always 1 | It schedules the checks and evaluates alerts in-process; two would run and alert twice. The rollout stops the old pod first. |
| frontend | `frontend.replicaCount` | Static files. |

## Secrets

Left empty, `secrets.jwtSecret`, `secrets.credentialsEncryptionKey` and the
bundled database password are generated at install and reused on upgrade. The
Secret is kept when the release is uninstalled. Back it up:
`CREDENTIALS_ENCRYPTION_KEY` decrypts the SMTP and webhook credentials stored
in the database, and without it they cannot be read.

While `seedAdmin` is set, the api resets that account's password to
`seedAdmin.password` at every start.

## Values

See [values.yaml](values.yaml): every value is commented there.

# Orchid Cloud

FastAPI service that backs the Orchid extension: a per-user event hub (SSE), per-machine reply routing, and a Bedrock-powered classifier.
For dev, runs on `localhost:8421`; for production, deploy to EC2/ECS with the same
API contract.

## Dev run

```bash
cd cloud
python -m venv .venv
source .venv/bin/activate            # or .venv\Scripts\activate on Windows
pip install -r requirements.txt

# AWS creds (Bedrock): boto3 resolves them from env vars, a shared profile, or an IAM role
export AWS_REGION=us-east-1
export AWS_ACCESS_KEY_ID=...
export AWS_SECRET_ACCESS_KEY=...

# Shared secret for the extension to authenticate
export ORCHID_CLOUD_API_KEYS=dev-local-key

uvicorn orchid_cloud.app:app --host 127.0.0.1 --port 8421 --reload
```

## Endpoints

### `GET /health`
Basic liveness check. No auth.

### `POST /v1/classify`
Classifies a Claude-agent-final-message.

**Headers:** `Authorization: Bearer <api-key>`

**Body:**
```json
{"message": "I've created the migration. Want to apply it to staging now?"}
```

**Response:**
```json
{
  "is_waiting": true,
  "summary": "Apply migration to staging now?",
  "options": [
    {"label": "Yes, apply", "reply": "yes"},
    {"label": "No, hold off", "reply": "no"}
  ],
  "confidence": 0.91,
  "tier": "cloud"
}
```

`tier` is one of `cloud` (fresh Bedrock call), `cloud-cache` (LRU hit).

## Environment

See [`.env.example`](.env.example).


| Var | Default | Purpose |
|---|---|---|
| `ORCHID_CLOUD_API_KEYS` | `dev-local-key` | Comma-separated bearer keys |
| `AWS_REGION` | `us-east-1` | Bedrock region |
| `ORCHID_BEDROCK_MODEL_ID` | Haiku 4.5 | Bedrock model ID (needs `us.` prefix) |
| `ORCHID_BEDROCK_MAX_TOKENS` | `200` | Output cap |
| `ORCHID_CLASSIFIER_CACHE_SIZE` | `512` | In-memory LRU cache entries |

## Smoke test

```bash
curl -s http://127.0.0.1:8421/health

curl -s -X POST http://127.0.0.1:8421/v1/classify \
  -H "Authorization: Bearer dev-local-key" \
  -H "Content-Type: application/json" \
  -d '{"message":"Deploy to staging now?"}'
```

## Other endpoints

| Method and path | Purpose |
|---|---|
| `POST /v1/events/ingest` | Local engine pushes an event, tagged with its `machine_id` |
| `GET /v1/events/stream` | SSE stream of events for mobile or web clients (header or `?key=` auth) |
| `POST /v1/events/{event_id}/reply` | Client sends a structured decision; routed to the originating machine |
| `GET /v1/replies/stream?machine_id=...` | SSE stream of replies for one machine's engine |
| `GET /v1/events/recent` | Recent events for first load or non-SSE clients |

The hub is in-memory and scoped per API key. A restart drops buffered events and clients reconnect.

## Deployment

`deploy/remote-setup.sh` is an idempotent setup script for an EC2 host: it creates a venv, seeds `/etc/orchid-cloud.env` with placeholder values (edit before going live), installs the `deploy/orchid-cloud.service` systemd unit and restarts it. Put the service behind a TLS reverse proxy.

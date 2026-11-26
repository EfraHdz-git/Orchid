#!/usr/bin/env bash
# Runs on the EC2 host — idempotent setup of the Orchid Cloud service.
# Assumes files have already been SCP'd to /var/www/api/orchid/
set -euo pipefail

APP_DIR="/var/www/api/orchid"
VENV_DIR="$APP_DIR/venv"
ENV_FILE="/etc/orchid-cloud.env"              # SELinux-readable location for secrets
SERVICE_FILE="/etc/systemd/system/orchid-cloud.service"

echo "[1/6] Ensure python + virtualenv"
if ! command -v python3 >/dev/null; then
  sudo dnf install -y python3 2>/dev/null || sudo yum install -y python3
fi

echo "[2/6] Create venv + install deps"
if [ ! -d "$VENV_DIR" ]; then
  python3 -m venv "$VENV_DIR"
fi
"$VENV_DIR/bin/pip" install --upgrade pip >/dev/null
"$VENV_DIR/bin/pip" install -r "$APP_DIR/requirements.txt"

echo "[3/6] Seed /etc/orchid-cloud.env if missing"
if [ ! -f "$ENV_FILE" ]; then
  sudo tee "$ENV_FILE" >/dev/null <<'EOF'
# Comma-separated list of bearer keys the cloud accepts.
# Each key = one user; share the same key across all their machines.
ORCHID_CLOUD_API_KEYS=change-me-before-sharing

# AWS region where Bedrock is enabled on this account.
AWS_REGION=us-east-1

# (optional) override Bedrock model / cache size
# ORCHID_BEDROCK_MODEL_ID=us.anthropic.claude-haiku-4-5-20251001-v1:0
# ORCHID_CLASSIFIER_CACHE_SIZE=512
EOF
  sudo chmod 640 "$ENV_FILE"
  sudo chown root:ec2-user "$ENV_FILE"
  echo "  → wrote default $ENV_FILE; EDIT IT before going live"
else
  echo "  → $ENV_FILE already present, leaving it alone"
fi

echo "[4/6] Install systemd unit"
sudo cp "$APP_DIR/deploy/orchid-cloud.service" "$SERVICE_FILE"
sudo systemctl daemon-reload

echo "[5/6] Log file"
sudo touch /var/log/orchid-cloud.log
sudo chown ec2-user:ec2-user /var/log/orchid-cloud.log

echo "[6/6] Enable + restart"
sudo systemctl enable orchid-cloud.service
sudo systemctl restart orchid-cloud.service
sleep 2
sudo systemctl --no-pager status orchid-cloud.service | head -15 || true

echo
echo "Done. Test locally on EC2:"
echo "  curl -s http://127.0.0.1:8421/health"

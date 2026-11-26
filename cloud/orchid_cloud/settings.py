"""Cloud API configuration — env-driven."""

from __future__ import annotations

import os

# Comma-separated list of valid bearer keys. For dev keep a single shared secret.
# In prod, issue per-user keys and check against a database.
ORCHID_CLOUD_API_KEYS: set[str] = {
    k.strip()
    for k in os.getenv("ORCHID_CLOUD_API_KEYS", "dev-local-key").split(",")
    if k.strip()
}

# AWS region where Bedrock is enabled on the account.
AWS_REGION: str = os.getenv("AWS_REGION", "us-east-1")

# Bedrock model ID. Haiku 4.5 with the required `us.` prefix.
BEDROCK_MODEL_ID: str = os.getenv(
    "ORCHID_BEDROCK_MODEL_ID",
    "us.anthropic.claude-haiku-4-5-20251001-v1:0",
)

# Max tokens the classifier may return.
BEDROCK_MAX_TOKENS: int = int(os.getenv("ORCHID_BEDROCK_MAX_TOKENS", "200"))

# How many classified messages to keep in memory before LRU eviction.
CLASSIFIER_CACHE_SIZE: int = int(os.getenv("ORCHID_CLASSIFIER_CACHE_SIZE", "512"))

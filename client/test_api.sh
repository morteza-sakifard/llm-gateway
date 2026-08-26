#!/bin/bash

# --- Configuration ---
GATEWAY_URL="http://localhost:8080"
CONFIG_URL="http://localhost:8081"
USER_TOKEN="token"
ADMIN_TOKEN="admin-token"
LOG_FILE="api_test_log.txt"
SEPARATOR="================================================================================\n"

# Function to clear the log file at the start
clear_log() {
    > "$LOG_FILE"
}

# Function to execute a test and log the request/response
run_test() {
    local method="$1"
    local url="$2"
    local token="$3"
    local data="$4"
    local description="$5"

    printf "TESTING: %s %s\n" "$method" "$url"
    printf "DESCRIPTION: %s\n" "$description"
    
    # Prepare headers
    local auth_header="Authorization: Bearer $token"
    local content_header="Content-Type: application/json"

    # Log the request details
    echo "Request: $method $url" >> "$LOG_FILE"
    echo "Description: $description" >> "$LOG_FILE"
    echo "Authorization: Bearer $token" >> "$LOG_FILE"
    if [ -n "$data" ]; then
        echo "Request Body:" >> "$LOG_FILE"
        echo "$data" | jq '.' >> "$LOG_FILE"
    fi
    echo "---" >> "$LOG_FILE"

    # Execute curl command
    response=$(curl -s -i -X "$method" \
        -H "$auth_header" \
        -H "$content_header" \
        --data-raw "$data" \
        "$url")

    # Separate headers from body
    response_header=$(echo "$response" | sed '/^\r$/q')
    response_body=$(echo "$response" | sed '1,/^\r$/d')

    # Log the response
    echo "Response Headers:" >> "$LOG_FILE"
    echo "$response_header" >> "$LOG_FILE"
    echo "---" >> "$LOG_FILE"
    echo "Response Body:" >> "$LOG_FILE"
    if echo "$response_body" | jq '.' 2>/dev/null; then
        echo "$response_body" | jq '.' >> "$LOG_FILE"
    else
        echo "$response_body" >> "$LOG_FILE"
    fi
    
    # Print formatted response to console
    if echo "$response_body" | jq '.' 2>/dev/null; then
        echo "$response_body" | jq '.'
    else
        echo "$response_body"
    fi

    printf "\n$SEPARATOR" | tee -a "$LOG_FILE"
}

# --- Test Execution ---

clear_log
printf "Starting API tests. Log will be saved to %s\n\n" "$LOG_FILE"
printf "$SEPARATOR" | tee -a "$LOG_FILE"

# 1. Configuration Server Tests
printf ">>> Testing Configuration Server Endpoints (:8081)\n\n"
run_test "GET" "$CONFIG_URL/" "" "" "Get root info"
run_test "GET" "$CONFIG_URL/health" "" "" "Health check before configuration"

# The main configuration payload
CONFIG_PAYLOAD=$(cat <<'EOF'
{
  "listen": ":8080",
  "redis": { "address": "localhost:6379", "password": "", "database": 0 },
  "teams": {
    "team-alpha": {
      "rate_limit": { "requests_per_minute": 1000, "tokens_per_minute": 50000 },
      "budget": 1500,
      "keys": {
        "token": {
          "rate_limit": { "requests_per_minute": 200, "tokens_per_minute": 10000 },
          "models": ["vllm", "mock"]
        }
      }
    }
  },
  "models": {
    "vllm": {
      "providers": [{ "name": "test-vllm", "url": "http://127.0.0.1:5455", "token": "vllm-token" }],
      "pricing": { "input_token_price": 0.3, "output_token_price": 0.6 }
    },
    "mock": {
      "providers": [{ "name": "test-mock", "url": "http://127.0.0.1:5455", "token": "mock-token" }]
    }
  }
}
EOF
)
run_test "POST" "$CONFIG_URL/config" "$ADMIN_TOKEN" "$CONFIG_PAYLOAD" "Submit initial configuration"
run_test "GET" "$CONFIG_URL/health" "" "" "Health check after configuration"

echo "Waiting for main gateway to initialize..."
sleep 5

# 2. Main Gateway Admin Tests
printf "\n>>> Testing Admin Endpoints (:8080/admin)\n\n"

# Health Checks
run_test "GET" "$GATEWAY_URL/admin/health" "$ADMIN_TOKEN" "" "Admin health check"
run_test "GET" "$GATEWAY_URL/admin/health/models" "$ADMIN_TOKEN" "" "Check health of all models"

# Team Management
TEAM_PAYLOAD='{"rate_limit":{"requests_per_minute":100,"tokens_per_minute":1000},"budget":500}'
run_test "POST" "$GATEWAY_URL/admin/teams/team-beta" "$ADMIN_TOKEN" "$TEAM_PAYLOAD" "Create a new team"
run_test "GET" "$GATEWAY_URL/admin/teams" "$ADMIN_TOKEN" "" "List all teams"
run_test "GET" "$GATEWAY_URL/admin/teams/team-beta" "$ADMIN_TOKEN" "" "Get a specific team"
run_test "PUT" "$GATEWAY_URL/admin/teams/team-beta/rpm?limit=150" "$ADMIN_TOKEN" "" "Update team RPM"
run_test "PUT" "$GATEWAY_URL/admin/teams/team-beta/tpm?limit=1500" "$ADMIN_TOKEN" "" "Update team TPM"
run_test "PUT" "$GATEWAY_URL/admin/teams/team-beta/budget?budget=750" "$ADMIN_TOKEN" "" "Update team budget"
run_test "POST" "$GATEWAY_URL/admin/teams/team-beta/usage/reset" "$ADMIN_TOKEN" "" "Reset team usage counter"

# Key Management
KEY_PAYLOAD='{"rate_limit":{"requests_per_minute":50,"tokens_per_minute":500},"models":["vllm"]}'
UPDATED_KEY_PAYLOAD='{"rate_limit":{"requests_per_minute":60,"tokens_per_minute":600},"models":["vllm", "mock"]}'
run_test "POST" "$GATEWAY_URL/admin/teams/team-beta/keys/token-beta" "$ADMIN_TOKEN" "$KEY_PAYLOAD" "Create a new key for team-beta"
run_test "GET" "$GATEWAY_URL/admin/teams/team-beta/keys/token-beta" "$ADMIN_TOKEN" "" "Get a specific key"
run_test "PUT" "$GATEWAY_URL/admin/teams/team-beta/keys/token-beta" "$ADMIN_TOKEN" "$UPDATED_KEY_PAYLOAD" "Update a key's configuration"
run_test "GET" "$GATEWAY_URL/admin/keys" "$ADMIN_TOKEN" "" "List all keys"
run_test "PUT" "$GATEWAY_URL/admin/teams/team-beta/keys/token-beta/rpm?limit=55" "$ADMIN_TOKEN" "" "Update key RPM"
run_test "PUT" "$GATEWAY_URL/admin/teams/team-beta/keys/token-beta/tpm?limit=550" "$ADMIN_TOKEN" "" "Update key TPM"

# Model Management
MODEL_PAYLOAD='{"providers":[{"name":"new-provider","url":"http://localhost:9999","token":"new-token"}],"pricing":{"input_token_price":0.1,"output_token_price":0.2}}'
UPDATED_MODEL_PAYLOAD='{"providers":[{"name":"new-provider-updated","url":"http://localhost:9998","token":"new-token-updated"}],"pricing":{"input_token_price":0.15,"output_token_price":0.25}}'
run_test "POST" "$GATEWAY_URL/admin/models/new-model" "$ADMIN_TOKEN" "$MODEL_PAYLOAD" "Create a new model"
run_test "GET" "$GATEWAY_URL/admin/models" "$ADMIN_TOKEN" "" "List all models"
run_test "GET" "$GATEWAY_URL/admin/models/new-model" "$ADMIN_TOKEN" "" "Get a specific model"
run_test "PUT" "$GATEWAY_URL/admin/models/new-model" "$ADMIN_TOKEN" "$UPDATED_MODEL_PAYLOAD" "Update a model"

# Usage Management
run_test "GET" "$GATEWAY_URL/admin/usage" "$ADMIN_TOKEN" "" "Get usage for all keys"
run_test "GET" "$GATEWAY_URL/admin/usage/token" "$ADMIN_TOKEN" "" "Get usage for a specific key"
run_test "POST" "$GATEWAY_URL/admin/usage/token/reset" "$ADMIN_TOKEN" "" "Reset a key's usage counter"

# Cleanup (Delete created resources)
printf "\n>>> Cleaning up created resources\n\n"
run_test "DELETE" "$GATEWAY_URL/admin/models/new-model" "$ADMIN_TOKEN" "" "Delete the new model"
run_test "DELETE" "$GATEWAY_URL/admin/teams/team-beta/keys/token-beta" "$ADMIN_TOKEN" "" "Delete the new key"
run_test "DELETE" "$GATEWAY_URL/admin/teams/team-beta" "$ADMIN_TOKEN" "" "Delete the new team"

# 3. Proxy Endpoint Tests
printf "\n>>> Testing Proxy Endpoints (:8080/v1)\n\n"

# List Models
run_test "GET" "$GATEWAY_URL/v1/models" "$USER_TOKEN" "" "List available models for the user key"

# Proxy Chat Completions
CHAT_PAYLOAD=$(cat <<'EOF'
{
  "model": "mock",
  "messages": [{"role": "user", "content": "This is a test."}],
  "max_tokens": 5
}
EOF
)
run_test "POST" "$GATEWAY_URL/v1/chat/completions" "$USER_TOKEN" "$CHAT_PAYLOAD" "Proxy a chat completion request"

printf "\nAll tests completed. Detailed results are in %s\n" "$LOG_FILE"


#!/bin/bash

CONFIG_FILE="config.json"
CONFIG_ENDPOINT="http://localhost:8081/config"
HEALTH_ENDPOINT="http://localhost:8081/health"

echo "LLM Gateway Configuration Script"
echo "================================"

# Check if config file exists
if [ ! -f "$CONFIG_FILE" ]; then
    echo "Error: Configuration file '$CONFIG_FILE' not found!"
    echo "Please create a configuration file with your settings."
    exit 1
fi

# Check if the config server is running
echo "Checking if configuration server is running..."
if ! curl -s "$HEALTH_ENDPOINT" -H "Authorization: Bearer admin-token" > /dev/null; then
    echo "Error: Configuration server is not running on port 8081"
    echo "Please start the LLM Gateway application first."
    exit 1
fi

# Check current health status
echo "Checking current server status..."
HEALTH_RESPONSE=$(curl -s "$HEALTH_ENDPOINT" -H "Authorization: Bearer admin-token")
echo "Current status: $HEALTH_RESPONSE"

# Send configuration
echo ""
echo "Sending configuration to the server..."
echo "Endpoint: $CONFIG_ENDPOINT"
echo "Config file: $CONFIG_FILE"
echo ""

RESPONSE=$(curl -s -w "\nHTTP_STATUS:%{http_code}\n" \
    -X POST \
    -H "Content-Type: application/json" \
    -H "Authorization: Bearer admin-token" \
    -d @"$CONFIG_FILE" \
    "$CONFIG_ENDPOINT")

# Parse response
BODY=$(echo "$RESPONSE" | sed '$d')
HTTP_STATUS=$(echo "$RESPONSE" | tail -n1 | sed 's/.*://')

echo "Response: $BODY"
echo "HTTP Status: $HTTP_STATUS"

if [ "$HTTP_STATUS" -eq 200 ]; then
    echo "Configuration sent successfully!"
else
    echo ""
    echo "Failed to send configuration."
    exit 1
fi
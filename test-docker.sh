#!/bin/bash
set -e

COMPOSE="docker compose -f compose.yaml --profile dev"

echo "=== Docket Docker Test Harness (dev profile) ==="
echo ""

echo "[1/4] Building and starting services..."
$COMPOSE up --build -d

echo "[2/4] Waiting for services to start..."
sleep 6

echo "[3/4] Sending test receipt..."
$COMPOSE run --rm sender docket:9100 thermal

echo ""
echo "Waiting 5 seconds for sync..."
sleep 5

echo "[4/4] Checking results..."
echo ""
echo "Docket readiness:"
curl -s http://localhost:8082/readyz || true
echo ""
echo "Docket status:"
curl -s http://localhost:8082/status | python3 -m json.tool 2>/dev/null || curl -s http://localhost:8082/status
echo ""
echo "Cloud receipts:"
curl -s http://localhost:8081/receipts/list | python3 -m json.tool 2>/dev/null || curl -s http://localhost:8081/receipts/list
echo ""

echo "Docket logs:"
$COMPOSE logs --tail=20 docket

echo ""
echo "To stop: $COMPOSE down"

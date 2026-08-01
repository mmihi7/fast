#!/bin/bash
set -e

echo "=== FAST Docker Test Harness ==="
echo ""

# Build and start services
echo "[1/4] Building and starting services..."
docker-compose up --build -d

# Wait for services
echo "[2/4] Waiting for services to start..."
sleep 5

# Send test receipt
echo "[3/4] Sending test receipt..."
docker-compose run --rm test-sender fast:9100

# Wait for sync
echo ""
echo "Waiting 5 seconds for sync..."
sleep 5

# Check results
echo "[4/4] Checking results..."
echo ""
echo "FAST status:"
curl -s http://localhost:8082/status | python3 -m json.tool 2>/dev/null || curl -s http://localhost:8082/status
echo ""
echo "Cloud receipts:"
curl -s http://localhost:8081/receipts/list | python3 -m json.tool 2>/dev/null || curl -s http://localhost:8081/receipts/list
echo ""

# Show logs
echo "FAST logs:"
docker-compose logs --tail=20 fast

echo ""
echo "To stop: docker-compose down"

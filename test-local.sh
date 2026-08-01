#!/bin/bash
set -e

echo "=== FAST Local Test Harness ==="
echo ""

# Build everything
echo "[1/6] Building..."
make test-tools build

# Create test config
cat > bin/test-config.json <<'EOF'
{
  "venue_id": "test-venue-001",
  "api_key": "test-key",
  "cloud_endpoint": "http://localhost:8081/api/printer/relay",
  "capture_mode": "tcp",
  "listen_addr": ":9101",
  "printer_addr": "localhost:9102",
  "printer_type": "thermal",
  "printer_code_page": "windows-1252",
  "ollama_endpoint": "http://localhost:11434",
  "ollama_model": "llama3.2",
  "db_path": "bin/test-fast.db"
}
EOF

# Clean up old test DB
rm -f bin/test-fast.db bin/test-fast.db-*

# Start mock printer in background
echo "[2/6] Starting mock printer on :9102..."
./bin/mock-printer :9102 &
PRINTER_PID=$!

# Start mock cloud in background
echo "[3/6] Starting mock cloud on :8081..."
./bin/mock-cloud :8081 &
CLOUD_PID=$!

# Start FAST in background
echo "[4/6] Starting FAST agent (GUI on http://localhost:3000)..."
./bin/fast -config bin/test-config.json -admin 127.0.0.1:8082 -gui 127.0.0.1:3000 &
FAST_PID=$!

# Give everything time to start
sleep 2

echo "[5/6] Sending test receipt..."
./bin/test-sender localhost:9101

# Wait for sync
echo ""
echo "Waiting 3 seconds for sync..."
sleep 3

echo "[6/6] Checking results..."
echo ""
echo "=== Admin API ==="
echo "Queue status:"
curl -s http://127.0.0.1:8082/status | python3 -m json.tool 2>/dev/null || curl -s http://127.0.0.1:8082/status
echo ""
echo "Config:"
curl -s http://127.0.0.1:8082/config | python3 -m json.tool 2>/dev/null || curl -s http://127.0.0.1:8082/config
echo ""

echo "=== GUI API ==="
echo "Receipts:"
curl -s http://127.0.0.1:3000/api/receipts | python3 -m json.tool 2>/dev/null || curl -s http://127.0.0.1:3000/api/receipts
echo ""

echo "=== Cloud ==="
echo "Cloud receipts:"
curl -s http://localhost:8081/receipts/list | python3 -m json.tool 2>/dev/null || curl -s http://localhost:8081/receipts/list
echo ""

echo "=== GUI ==="
echo "Open http://localhost:3000 in your browser to view receipts"
echo ""

# Cleanup
echo "Cleaning up..."
kill $FAST_PID $CLOUD_PID $PRINTER_PID 2>/dev/null || true
wait 2>/dev/null || true
rm -f bin/test-fast.db bin/test-fast.db-*

echo "Done."

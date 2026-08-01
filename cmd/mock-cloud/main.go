package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
)

// mock-cloud simulates the tabeza-staff printer/relay API for testing FAST agents.
type Server struct {
	mu       sync.Mutex
	printJobs []map[string]interface{}
}

func main() {
	addr := ":8081"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}

	s := &Server{printJobs: []map[string]interface{}{}}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/printer/relay", s.handleRelay)
	mux.HandleFunc("/api/printer/relay/", s.handleRelay)
	mux.HandleFunc("/receipts/", s.handleReceiptGet) // legacy compatibility
	mux.HandleFunc("/receipts", s.handleRelay)         // legacy compatibility

	fmt.Printf("mock-cloud (tabeza-staff printer/relay) listening on %s\n", addr)
	fmt.Printf("  POST /api/printer/relay  - receive parsed receipt from FAST\n")
	fmt.Printf("  GET  /receipts/{id}      - get receipt status (legacy)\n")
	fmt.Println()

	if err := http.ListenAndServe(addr, mux); err != nil {
		fmt.Fprintf(os.Stderr, "server error: %v\n", err)
		os.Exit(1)
	}
}

func (s *Server) handleRelay(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"success":false,"error":"POST only"}`, http.StatusMethodNotAllowed)
		return
	}

	body, _ := io.ReadAll(r.Body)
	var payload map[string]interface{}
	if err := json.Unmarshal(body, &payload); err != nil {
		http.Error(w, `{"success":false,"error":"Invalid JSON payload"}`, http.StatusBadRequest)
		return
	}

	// Validate required: barId
	if payload["barId"] == nil || payload["barId"] == "" {
		http.Error(w, `{"success":false,"error":"Missing required field: barId"}`, http.StatusBadRequest)
		return
	}

	// Check for duplicate by jobId in metadata
	jobId := ""
	if meta, ok := payload["metadata"].(map[string]interface{}); ok {
		if jid, ok := meta["jobId"].(string); ok {
			jobId = jid
			s.mu.Lock()
			for _, existing := range s.printJobs {
				if em, ok := existing["metadata"].(map[string]interface{}); ok {
					if ej, ok := em["jobId"].(string); ok && ej == jobId {
						s.mu.Unlock()
						fmt.Printf("[mock-cloud] Duplicate receipt detected (jobId: %s)\n", jobId)
						w.Header().Set("Content-Type", "application/json")
						json.NewEncoder(w).Encode(map[string]interface{}{
							"success":   true,
							"jobId":     existing["id"],
							"duplicate": true,
							"message":   "Print job already received",
						})
						return
					}
				}
			}
			s.mu.Unlock()
		}
	}

	// Store the print job
	s.mu.Lock()
	jobNum := len(s.printJobs) + 1
	jobID := fmt.Sprintf("job_%d", jobNum)
	payload["id"] = jobID
	s.printJobs = append(s.printJobs, payload)
	count := len(s.printJobs)
	s.mu.Unlock()

	// Log what we received
	fmt.Printf("[mock-cloud] Print job #%d accepted\n", count)
	fmt.Printf("  barId: %v\n", payload["barId"])
	fmt.Printf("  driverId: %v\n", payload["driverId"])
	fmt.Printf("  timestamp: %v\n", payload["timestamp"])

	if pd, ok := payload["parsedData"].(map[string]interface{}); ok {
		fmt.Printf("  total: %v\n", pd["total"])
		fmt.Printf("  items: %d\n", len(pd["items"].([]interface{})))
		fmt.Printf("  vendorName: %v\n", pd["vendorName"])
		fmt.Printf("  taxPin: %v\n", pd["taxPin"])
		fmt.Printf("  confidence: %v\n", pd["confidence"])
	}

	if meta, ok := payload["metadata"].(map[string]interface{}); ok {
		fmt.Printf("  source: %v\n", meta["source"])
		fmt.Printf("  parsing_method: %v\n", meta["parsing_method"])
		fmt.Printf("  jobId: %v\n", meta["jobId"])
	}
	fmt.Println()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"jobId":   jobID,
		"message": "Print job received and queued for assignment",
	})
}

// handleReceiptGet provides legacy compatibility for listing receipts
func (s *Server) handleReceiptGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method_not_allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	path := r.URL.Path

	// /receipts/list
	if path == "/receipts/list" {
		s.mu.Lock()
		defer s.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"total":    len(s.printJobs),
			"limit":    50,
			"offset":   0,
			"print_jobs": s.printJobs,
		})
		return
	}

	// /receipts/{id}
	if len(path) > len("/receipts/") {
		receiptID := path[len("/receipts/"):]
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, job := range s.printJobs {
			if job["id"] == receiptID {
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(job)
				return
			}
		}
	}

	http.Error(w, `{"error":"not_found","message":"Receipt not found"}`, http.StatusNotFound)
}
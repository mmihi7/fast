package main

import (
	"fmt"
	"net"
	"os"
	"time"
)

// test-sender simulates a POS sending receipt data.
// Usage: test-sender [host:port] [thermal|inkjet]
func main() {
	target := "localhost:9100"
	mode := "thermal"
	if len(os.Args) > 1 {
		target = os.Args[1]
	}
	if len(os.Args) > 2 {
		mode = os.Args[2]
	}

	var receipt []byte

	if mode == "inkjet" {
		// ESC/P2 style receipt for Epson inkjet
		esc := byte(0x1B)
		receipt = append(receipt, esc, '@') // Initialize
		receipt = append(receipt, esc, 'x', 1) // Proportional mode
		receipt = append(receipt, "TABEZA CAFE\r\n"...)
		receipt = append(receipt, "Nairobi, Kenya\r\n"...)
		receipt = append(receipt, "------------------------------\r\n"...)
		receipt = append(receipt, "1x Cappuccino        250.00\r\n"...)
		receipt = append(receipt, "2x Samosa            200.00\r\n"...)
		receipt = append(receipt, "1x Mango Juice       180.00\r\n"...)
		receipt = append(receipt, "------------------------------\r\n"...)
		receipt = append(receipt, "Subtotal             630.00\r\n"...)
		receipt = append(receipt, "VAT 16%              100.80\r\n"...)
		receipt = append(receipt, "------------------------------\r\n"...)
		receipt = append(receipt, "TOTAL                730.80\r\n"...)
		receipt = append(receipt, "Receipt #00142\r\n"...)
		receipt = append(receipt, "26/07/2026 14:32\r\n"...)
		receipt = append(receipt, "Thank you!\r\n"...)
		receipt = append(receipt, 0x0C) // Form feed
	} else {
		// ESC/POS thermal receipt
		esc := byte(0x1B)
		gs := byte(0x1D)
		receipt = append(receipt, esc, '@')
		receipt = append(receipt, esc, 'a', 1)
		receipt = append(receipt, esc, 'E', 1)
		receipt = append(receipt, "TABEZA CAFE\n"...)
		receipt = append(receipt, esc, 'E', 0)
		receipt = append(receipt, "Nairobi, Kenya\n"...)
		receipt = append(receipt, "------------------------------\n"...)
		receipt = append(receipt, esc, 'a', 0)
		receipt = append(receipt, "1x Cappuccino        250.00\n"...)
		receipt = append(receipt, "2x Samosa            200.00\n"...)
		receipt = append(receipt, "1x Mango Juice       180.00\n"...)
		receipt = append(receipt, "------------------------------\n"...)
		receipt = append(receipt, "Subtotal             630.00\n"...)
		receipt = append(receipt, "VAT 16%              100.80\n"...)
		receipt = append(receipt, "------------------------------\n"...)
		receipt = append(receipt, esc, 'E', 1)
		receipt = append(receipt, "TOTAL                730.80\n"...)
		receipt = append(receipt, esc, 'E', 0)
		receipt = append(receipt, "Receipt #00142\n"...)
		receipt = append(receipt, "26/07/2026 14:32\n"...)
		receipt = append(receipt, "Thank you!\n"...)
		receipt = append(receipt, gs, 'V', 1)
	}

	fmt.Printf("Connecting to %s (mode=%s)...\n", target, mode)
	conn, err := net.Dial("tcp", target)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to connect: %v\n", err)
		os.Exit(1)
	}
	defer conn.Close()

	fmt.Printf("Sending %d bytes...\n", len(receipt))
	_, err = conn.Write(receipt)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to write: %v\n", err)
		os.Exit(1)
	}

	time.Sleep(500 * time.Millisecond)
	fmt.Println("Done.")
}

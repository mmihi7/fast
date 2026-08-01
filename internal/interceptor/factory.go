package interceptor

import (
	"fmt"
)

// Interceptor is the common interface for all capture modes.
type Interceptor interface {
	Start() error
	Stop() error
}

// New creates the appropriate interceptor based on config.
func New(mode, listenAddr, printerAddr, usbDevice, usbForward, filePath, serialPort string, serialBaud int, handler Handler) (Interceptor, error) {
	switch mode {
	case "tcp", "":
		return NewTCP(listenAddr, printerAddr, handler), nil
	case "usb":
		return NewUSB(usbDevice, usbForward, handler)
	case "file":
		return NewFile(filePath, handler), nil
	case "serial":
		return NewSerial(serialPort, serialBaud, handler)
	default:
		return nil, fmt.Errorf("unknown capture mode: %s", mode)
	}
}

package toolcontract

import "testing"

func TestTransportTimeout(t *testing.T) {
	tests := map[string]bool{
		"Post \"http://ha:8123/api/services/backup/create\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)": true,
		"net/http: timeout awaiting response headers":  true,
		"read tcp 1.2.3.4:5->6.7.8.9:443: i/o timeout": true,
		"HTTP 400: invalid service data":               false,
		"401 Unauthorized":                             false,
		"":                                             false,
	}
	for msg, expected := range tests {
		result := TransportTimeout(msg)
		if result != expected {
			t.Errorf("TransportTimeout(%q) = %v, want %v", msg, result, expected)
		}
	}
}

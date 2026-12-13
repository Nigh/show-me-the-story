package llm

import (
	"testing"

	"showmethestory/internal/config"
)

func TestValidateConfigBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		wantErr bool
	}{
		{"https", "https://api.example.com/v1", false},
		{"http loopback", "http://127.0.0.1:11434/v1", false},
		{"empty host", "http:///v1", true},
		{"file scheme", "file:///etc/passwd", true},
		{"ftp scheme", "ftp://example.com/v1", true},
		{"userinfo", "https://user:pass@api.example.com/v1", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateConfig(&config.APIConfig{BaseURL: tt.baseURL, Model: "model"})
			if (err != nil) != tt.wantErr {
				t.Fatalf("ValidateConfig() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

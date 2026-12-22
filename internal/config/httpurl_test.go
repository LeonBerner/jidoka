package config

import "testing"

func TestAnHTTPURLHasAHostAndNoCredentials(t *testing.T) {
	for text, valid := range map[string]bool{
		"https://hooks.example.com/services/x": true,
		"http://localhost:4318":                true,
		"ftp://hooks.example.com":              false,
		"hooks.example.com":                    false,
		"https:///services":                    false,
		"https://user@hooks.example.com":       false,
		"https://user:pass@hooks.example.com":  false,
	} {
		if err := checkHTTPURL(text); (err == nil) != valid {
			t.Errorf("checkHTTPURL(%q) = %v, want valid = %t", text, err, valid)
		}
	}
}

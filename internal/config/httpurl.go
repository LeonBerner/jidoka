package config

import (
	"errors"
	"net/url"
)

// The error reads on from the name of the setting.
func checkHTTPURL(text string) error {
	parsed, err := url.Parse(text)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return errors.New("must be an http or https URL with no user name or password")
	}
	return nil
}

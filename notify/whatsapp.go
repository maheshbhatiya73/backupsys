package notify

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"
)

type WhatsAppCfg struct {
	URL, AppKey, AuthKey, To string
	Enabled bool
}

func SendWhatsApp(c WhatsAppCfg, message string) error {
	if !c.Enabled { return nil }
	body := map[string]string{
		"app_key": c.AppKey,
		"auth_key": c.AuthKey,
		"to": c.To,
		"message": message,
	}
	b, _ := json.Marshal(body)
	httpClient := &http.Client{ Timeout: 10 * time.Second }
	resp, err := httpClient.Post(c.URL, "application/json", bytes.NewReader(b))
	if err != nil { return err }
	defer resp.Body.Close()
	if resp.StatusCode >= 300 { return nil } // ignore
	return nil
}

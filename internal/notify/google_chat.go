package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type gchatPayload struct {
	Text    string      `json:"text"`
	CardsV2 []gchatCard `json:"cardsV2"`
}

type gchatCard struct {
	CardID string        `json:"cardId"`
	Card   gchatCardBody `json:"card"`
}

type gchatCardBody struct {
	Header   gchatHeader    `json:"header"`
	Sections []gchatSection `json:"sections"`
}

type gchatHeader struct {
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
}

type gchatSection struct {
	Widgets []gchatWidget `json:"widgets"`
}

type gchatWidget struct {
	DecoratedText *gchatDecoratedText `json:"decoratedText,omitempty"`
}

type gchatDecoratedText struct {
	TopLabel string `json:"topLabel"`
	Text     string `json:"text"`
	WrapText bool   `json:"wrapText"`
}

func sendGoogleChat(ctx context.Context, client *http.Client, webhookURL string, allowHTTP bool, ev FailureEvent) error {
	if err := validateWebhookURL(webhookURL, allowHTTP); err != nil {
		return err
	}
	trimmedURL := strings.TrimSpace(webhookURL)

	payload := gchatPayload{
		Text: ev.shortSummary(),
		CardsV2: []gchatCard{
			{
				CardID: "netivo-backup-alert",
				Card: gchatCardBody{
					Header: gchatHeader{
						Title:    ev.title(),
						Subtitle: fmt.Sprintf("%s · %s", ev.displayHost(), ev.displayTime()),
					},
					Sections: []gchatSection{
						{
							Widgets: []gchatWidget{
								{DecoratedText: &gchatDecoratedText{TopLabel: "Database", Text: ev.DBTarget, WrapText: true}},
								{DecoratedText: &gchatDecoratedText{TopLabel: "Mode / Trigger", Text: fmt.Sprintf("%s · %s", ev.TransferMode, ev.Trigger), WrapText: true}},
								{DecoratedText: &gchatDecoratedText{TopLabel: "Duration", Text: ev.displayDuration(), WrapText: true}},
								{DecoratedText: &gchatDecoratedText{TopLabel: "Error", Text: ev.displayError(), WrapText: true}},
							},
						},
					},
				},
			},
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode Google Chat payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, trimmedURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create Google Chat request: %s", sanitizeURLError(err, trimmedURL))
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Google Chat webhook request failed: %s", sanitizeURLError(err, trimmedURL))
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := strings.TrimSpace(string(respBody))
		if detail != "" {
			return fmt.Errorf("Google Chat webhook returned HTTP %d: %s", resp.StatusCode, detail)
		}
		return fmt.Errorf("Google Chat webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

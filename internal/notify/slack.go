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

type slackPayload struct {
	Text   string       `json:"text"`
	Blocks []slackBlock `json:"blocks"`
}

type slackBlock struct {
	Type   string      `json:"type"`
	Text   *slackText  `json:"text,omitempty"`
	Fields []slackText `json:"fields,omitempty"`
}

type slackText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func sendSlack(ctx context.Context, client *http.Client, webhookURL string, allowHTTP bool, ev FailureEvent) error {
	if err := validateWebhookURL(webhookURL, allowHTTP); err != nil {
		return err
	}
	trimmedURL := strings.TrimSpace(webhookURL)

	payload := slackPayload{
		Text: ev.shortSummary(),
		Blocks: []slackBlock{
			{
				Type: "header",
				Text: &slackText{
					Type: "plain_text",
					Text: ev.title(),
				},
			},
			{
				Type: "section",
				Fields: []slackText{
					{Type: "mrkdwn", Text: fmt.Sprintf("*Profile:*\n%s", ev.ProfileName)},
					{Type: "mrkdwn", Text: fmt.Sprintf("*Database:*\n`%s`", ev.DBTarget)},
					{Type: "mrkdwn", Text: fmt.Sprintf("*Mode / Trigger:*\n%s · %s", ev.TransferMode, ev.Trigger)},
					{Type: "mrkdwn", Text: fmt.Sprintf("*Host / Duration:*\n%s · %s", ev.displayHost(), ev.displayDuration())},
				},
			},
			{
				Type: "section",
				Text: &slackText{
					Type: "mrkdwn",
					Text: fmt.Sprintf("*Error:*\n```%s```", ev.displayError()),
				},
			},
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode Slack payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, trimmedURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create Slack request: %s", sanitizeURLError(err, trimmedURL))
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Slack webhook request failed: %s", sanitizeURLError(err, trimmedURL))
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := strings.TrimSpace(string(respBody))
		if detail != "" {
			return fmt.Errorf("Slack webhook returned HTTP %d: %s", resp.StatusCode, detail)
		}
		return fmt.Errorf("Slack webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

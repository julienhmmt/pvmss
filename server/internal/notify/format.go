package notify

import (
	"encoding/json"
	"fmt"
	"pvmss/server/internal/store"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Webhook formats.
const (
	FormatJSON    = "json"
	FormatSlack   = "slack"
	FormatTeams   = "teams"
	FormatDiscord = "discord"
)

// Formats returns the supported webhook formats.
func Formats() []string { return []string{FormatJSON, FormatSlack, FormatTeams, FormatDiscord} }

// ValidFormat reports whether format is supported.
func ValidFormat(format string) bool { return slices.Contains(Formats(), format) }

type fact struct{ label, value string }

// event is the generic JSON body, a public contract (docs/configuration.md).
type event struct {
	ID        string                 `json:"id"`
	Event     string                 `json:"event"`
	CreatedAt string                 `json:"createdAt"`
	Data      store.NotificationData `json:"data"`
}

// render builds the request body for one format. Text typed by users is
// escaped for each chat tool, so it cannot add mentions or hide a link behind
// other words. The tools still make a bare URL clickable.
func render(format string, d store.Delivery) ([]byte, error) {
	title, facts := describe(d)

	var body any

	switch format {
	case FormatJSON:
		body = event{ID: d.EventID, Event: d.Event, CreatedAt: d.CreatedAt.UTC().Format(time.RFC3339), Data: d.Data}
	case FormatSlack:
		body = slackMessage(title, facts)
	case FormatTeams:
		body = teamsMessage(title, facts)
	case FormatDiscord:
		body = discordMessage(title, facts)
	default:
		return nil, fmt.Errorf("unknown webhook format %q", format)
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode webhook body: %w", err)
	}

	return encoded, nil
}

var titles = map[string]string{
	store.EventQuotaRequested:     "New quota request",
	store.EventQuotaDecided:       "Quota request decided",
	store.EventSnapshotFailed:     "Automatic snapshot failed",
	store.EventClusterUnreachable: "Cluster unreachable",
	store.EventLeaseExpiring:      "VM lease expiring soon",
	store.EventLeaseExpired:       "VM lease expired",
	store.EventTest:               "Test notification from PVMSS",
}

var failures = map[string]string{
	"cap_reached":         "snapshot limit reached",
	"create_failed":       "Proxmox could not create the snapshot",
	"cluster_unavailable": "the cluster data could not be read",
}

var leaseActions = map[string]string{"stopped": "VM stopped", "deleted": "VM deleted"}

func describe(d store.Delivery) (string, []fact) {
	title, known := titles[d.Event]
	if !known {
		title = d.Event
	}

	data := d.Data

	vm := data.VMName
	if data.VMID != 0 {
		vm = strings.TrimSpace(fmt.Sprintf("%s (%d)", data.VMName, data.VMID))
	}

	failure, known := failures[data.Failure]
	if !known {
		failure = data.Failure
	}

	all := []fact{
		{"User", data.User},
		{"Cluster", data.Cluster},
		{"Pool", data.Pool},
		{"VM", vm},
		{"Decision", decision(data.Status)},
		{"Current quota", quota(data.CurrentQuota)},
		{"Requested quota", quota(data.RequestedQuota)},
		{"Granted quota", quota(data.GrantedQuota)},
		{"Reason", data.Reason},
		{"Decided by", data.DecidedBy},
		{"Comment", data.Comment},
		{"Cause", failure},
		{"Since", data.Since},
		{"Lease expiry", data.ExpiresAt},
		{"Action", leaseActions[data.Action]},
		{"Deleted after", data.DeletesAt},
	}

	facts := make([]fact, 0, len(all))

	for _, item := range all {
		// One line per value: a line break could fake another field.
		if value := strings.Join(strings.Fields(item.value), " "); value != "" {
			facts = append(facts, fact{item.label, value})
		}
	}

	return title, facts
}

// decision hides "pending", which says nothing on a new request.
func decision(status string) string {
	if status == store.QuotaRequestPending {
		return ""
	}

	return status
}

// quota prints an allowance; -1 means no limit.
func quota(value *int) string {
	switch {
	case value == nil:
		return ""
	case *value < 0:
		return "unlimited"
	default:
		return strconv.Itoa(*value)
	}
}

var slackEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func slackMessage(title string, facts []fact) any {
	var text strings.Builder

	text.WriteString("*" + slackEscaper.Replace(title) + "*")

	for _, item := range facts {
		text.WriteString("\n" + item.label + ": " + slackEscaper.Replace(item.value))
	}

	return map[string]any{"text": text.String()}
}

var discordEscaper = strings.NewReplacer(
	`\`, `\\`, "*", `\*`, "_", `\_`, "~", `\~`, "`", "\\`", "|", `\|`, "[", `\[`, "]", `\]`,
	"(", `\(`, ")", `\)`, "<", `\<`, ">", `\>`, "#", `\#`,
)

func discordMessage(title string, facts []fact) any {
	fields := make([]map[string]any, 0, len(facts))
	for _, item := range facts {
		fields = append(fields, map[string]any{"name": item.label, "value": discordEscaper.Replace(item.value)})
	}

	return map[string]any{
		"embeds":           []any{map[string]any{"title": title, "fields": fields}},
		"allowed_mentions": map[string]any{"parse": []string{}},
	}
}

// cardItem is one Adaptive Card element: a text block, a rich text block or
// a run of plain text inside one.
type cardItem struct {
	Type    string     `json:"type"`
	Text    string     `json:"text,omitempty"`
	Weight  string     `json:"weight,omitempty"`
	Size    string     `json:"size,omitempty"`
	Spacing string     `json:"spacing,omitempty"`
	Wrap    bool       `json:"wrap,omitempty"`
	Inlines []cardItem `json:"inlines,omitempty"`
}

type adaptiveCard struct {
	Schema  string     `json:"$schema"`
	Type    string     `json:"type"`
	Version string     `json:"version"`
	Body    []cardItem `json:"body"`
}

type cardAttachment struct {
	ContentType string       `json:"contentType"`
	Content     adaptiveCard `json:"content"`
}

type cardMessage struct {
	Type        string           `json:"type"`
	Attachments []cardAttachment `json:"attachments"`
}

// teamsMessage is the Adaptive Card a Teams "Workflows" webhook expects. Text
// runs are plain text: Teams does not read Markdown in them.
func teamsMessage(title string, facts []fact) any {
	body := []cardItem{{Type: "TextBlock", Text: title, Weight: "Bolder", Size: "Medium", Wrap: true}}

	for _, item := range facts {
		body = append(body, cardItem{Type: "RichTextBlock", Spacing: "Small", Inlines: []cardItem{
			{Type: "TextRun", Text: item.label + ": ", Weight: "Bolder"},
			{Type: "TextRun", Text: item.value},
		}})
	}

	return cardMessage{Type: "message", Attachments: []cardAttachment{{
		ContentType: "application/vnd.microsoft.card.adaptive",
		Content:     adaptiveCard{Schema: "http://adaptivecards.io/schemas/adaptive-card.json", Type: "AdaptiveCard", Version: "1.4", Body: body},
	}}}
}

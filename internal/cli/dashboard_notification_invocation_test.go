package cli

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ben-ranford/lopper/internal/analysis"
	"github.com/ben-ranford/lopper/internal/app"
	"github.com/ben-ranford/lopper/internal/notify"
)

type dashboardDeliveryRecorder struct {
	deliveries []notify.Delivery
	err        error
}

func (r *dashboardDeliveryRecorder) Notify(_ context.Context, delivery notify.Delivery) error {
	r.deliveries = append(r.deliveries, delivery)
	return r.err
}

func TestDashboardCLINotificationsAreOptInAndTrusted(t *testing.T) {
	const envTarget = "https://env.invalid/fixture"
	const cliTarget = "https://cli.invalid/fixture"
	t.Setenv(notify.EnvOn, "")
	t.Setenv(notify.EnvSlackWebhook, envTarget)
	t.Setenv(notify.EnvTeamsWebhook, "")

	config := filepath.Join(t.TempDir(), "dashboard.yml")
	argv := []string{"dashboard", "--config", config, dashboardAnalysisPolicyPreviewFlag}
	tests := []struct {
		name   string
		config string
		flags  []string
		target string
		envOn  string
	}{
		{name: "ordinary run ignores ambient targets"},
		{
			name:   "CLI endpoint uses the default trigger",
			flags:  []string{"--notify-slack", cliTarget},
			target: cliTarget,
		},
		{
			name: "config endpoint cannot opt in",
			config: `  notifications:
    slack:
      webhook: https://ignored.invalid/fixture
`,
		},
		{
			name:   "config trigger opts into environment target",
			config: "  notifications:\n    slack:\n      on: always\n      webhook: https://ignored.invalid/fixture\n",
			target: envTarget,
		},
		{
			name:   "environment trigger takes precedence over config",
			config: "  notifications:\n    on: always\n",
			envOn:  "regression",
		},
		{
			name:   "CLI trigger and endpoint take precedence",
			config: "  notifications:\n    on: regression\n",
			flags:  []string{"--notify-on", "always", "--notify-slack", cliTarget},
			target: cliTarget,
			envOn:  "regression",
		},
		{
			name:  "regression trigger requires comparison",
			flags: []string{"--notify-on", "regression"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv(notify.EnvOn, test.envOn)
			content := "dashboard:\n  repos:\n    - path: api\n    - path: worker\n" + test.config
			if err := os.WriteFile(config, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			req := mustParseArgs(t, append(append([]string{}, argv...), test.flags...))
			recorder := &dashboardInvocationRecorder{calls: make(map[string]analysis.Request)}
			notifications := &dashboardDeliveryRecorder{}
			application := &app.App{
				Analyzer: recorder,
				Notify:   notify.NewDispatcher(map[notify.Channel]notify.Notifier{notify.ChannelSlack: notifications}),
			}
			if _, err := application.Execute(t.Context(), req); err != nil {
				t.Fatal(err)
			}
			if len(recorder.calls) != 2 {
				t.Fatalf("got %d analyses, want two", len(recorder.calls))
			}
			assertDashboardDelivery(t, notifications.deliveries, test.target)
		})
	}
}

func assertDashboardDelivery(t *testing.T, deliveries []notify.Delivery, target string) {
	t.Helper()
	if target == "" {
		if len(deliveries) != 0 {
			t.Fatalf("got %d dashboard deliveries, want none", len(deliveries))
		}
		return
	}
	if len(deliveries) != 1 {
		t.Fatalf("got %d dashboard deliveries, want one", len(deliveries))
	}
	delivery := deliveries[0]
	if delivery.WebhookURL != target || delivery.Report.RepoPath != "dashboard" {
		t.Fatalf("expected one dashboard delivery to %q, got %#v", target, delivery)
	}
}

func TestDashboardCLIRejectsInvalidNotificationSettings(t *testing.T) {
	if _, err := ParseArgs([]string{"dashboard", "--repos", ".", "--notify-on", "unexpected", dashboardAnalysisPolicyPreviewFlag}); err == nil {
		t.Fatal("expected invalid CLI trigger to fail")
	}

	config := filepath.Join(t.TempDir(), "dashboard.yml")
	const yaml = `dashboard:
  repos:
    - path: api
  notifications:
    teams:
      on: unexpected
`
	if err := os.WriteFile(config, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	req := mustParseArgs(t, []string{"dashboard", "--config", config, dashboardAnalysisPolicyPreviewFlag})
	recorder := &dashboardInvocationRecorder{calls: make(map[string]analysis.Request)}
	application := &app.App{Analyzer: recorder}
	if _, err := application.Execute(t.Context(), req); err == nil || len(recorder.calls) != 0 {
		t.Fatalf("invalid config trigger must fail before analysis, calls=%#v error=%v", recorder.calls, err)
	}

	t.Setenv(notify.EnvOn, "unexpected")
	req = mustParseArgs(t, []string{"dashboard", "--repos", ".", "--notify-on", "always", dashboardAnalysisPolicyPreviewFlag})
	if _, err := application.Execute(t.Context(), req); err == nil {
		t.Fatal("expected an invalid trigger source to fail")
	}
}

func TestDashboardCLIRejectsEffectiveBreachTrigger(t *testing.T) {
	const target = "https://fixture.invalid/notification"
	t.Setenv(notify.EnvOn, "breach")
	t.Setenv(notify.EnvSlackWebhook, "")
	t.Setenv(notify.EnvTeamsWebhook, "")

	analyzer := &dashboardInvocationRecorder{calls: make(map[string]analysis.Request)}
	notifier := &dashboardDeliveryRecorder{}
	application := &app.App{
		Analyzer: analyzer,
		Notify:   notify.NewDispatcher(map[notify.Channel]notify.Notifier{notify.ChannelTeams: notifier}),
	}

	base := []string{"dashboard", "--repos", t.TempDir(), "--notify-teams", target, dashboardAnalysisPolicyPreviewFlag}
	req := mustParseArgs(t, base)
	if _, err := application.Execute(t.Context(), req); err == nil || !strings.Contains(err.Error(), "the \"breach\" notification trigger") {
		t.Fatalf("expected an error for the effective breach trigger, got %v", err)
	}
	if len(analyzer.calls) != 0 || len(notifier.deliveries) != 0 {
		t.Fatalf("invalid trigger ran %d analyses and sent %d notifications", len(analyzer.calls), len(notifier.deliveries))
	}

	req = mustParseArgs(t, append(base, "--notify-on", "always"))
	if _, err := application.Execute(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	assertDashboardDelivery(t, notifier.deliveries, target)
}

func TestDashboardCLIRoutesNotificationWarningsByFormat(t *testing.T) {
	const target = "https://fixture.invalid/private-token"
	t.Setenv(notify.EnvOn, "")
	t.Setenv(notify.EnvSlackWebhook, "")
	t.Setenv(notify.EnvTeamsWebhook, "")

	for _, format := range []string{"csv", "html", "json"} {
		t.Run(format, func(t *testing.T) {
			repo := t.TempDir()
			notifier := &dashboardDeliveryRecorder{err: errors.New("delivery unavailable for " + target)}
			application := &app.App{
				Analyzer: &dashboardInvocationRecorder{calls: make(map[string]analysis.Request)},
				Notify:   notify.NewDispatcher(map[notify.Channel]notify.Notifier{notify.ChannelSlack: notifier}),
			}
			var stdout, stderr bytes.Buffer
			command := New(application, &stdout, &stderr)
			if code := command.Run(t.Context(), []string{"dashboard", "--repos", repo, "--format", format, "--notify-slack", target, dashboardAnalysisPolicyPreviewFlag}); code != 0 {
				t.Fatalf("delivery warning changed the exit status to %d, stderr=%q", code, stderr.String())
			}
			assertDashboardDelivery(t, notifier.deliveries, target)
			if strings.Contains(stdout.String()+stderr.String(), "private-token") {
				t.Fatal("delivery warning exposed the webhook token")
			}

			assertDashboardNotificationOutput(t, format, stdout.String(), stderr.String())
		})
	}
}

func assertDashboardNotificationOutput(t *testing.T, format, stdout, stderr string) {
	t.Helper()
	const warning = "notification delivery failed for slack"
	switch format {
	case "csv":
		reader := csv.NewReader(strings.NewReader(stdout))
		reader.FieldsPerRecord = -1
		if _, err := reader.ReadAll(); err != nil {
			t.Fatalf("could not parse the dashboard CSV: %v", err)
		}
	case "html":
		if !strings.Contains(stdout, "<html") {
			t.Fatalf("missing HTML report: %q", stdout)
		}
	case "json":
		var output struct {
			Warnings []string `json:"warnings"`
		}
		if err := json.Unmarshal([]byte(stdout), &output); err != nil || len(output.Warnings) != 1 || !strings.Contains(output.Warnings[0], warning) || stderr != "" {
			t.Fatalf("expected one JSON warning, got %v, stderr=%q, error=%v", output.Warnings, stderr, err)
		}
		return
	}
	if !strings.Contains(stderr, "warning: "+warning) || strings.Contains(stdout, warning) {
		t.Fatalf("expected delivery warning on stderr, got stdout=%q, stderr=%q", stdout, stderr)
	}
}

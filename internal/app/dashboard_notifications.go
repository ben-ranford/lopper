package app

import (
	"context"
	"fmt"
	"os"

	"github.com/ben-ranford/lopper/internal/dashboard"
	"github.com/ben-ranford/lopper/internal/notify"
	"github.com/ben-ranford/lopper/internal/report"
)

// A CLI invocation supplies the flag layer even when no flags were used.
// A nil flag layer keeps notification delivery disabled.
func resolveDashboardNotifications(settings *dashboard.ConfigNotifications, cli *notify.Overrides) (notify.Config, error) {
	if cli == nil {
		return notify.Config{}, nil
	}

	configOverrides, err := dashboardNotificationTriggers(settings)
	if err != nil {
		return notify.Config{}, err
	}
	if configOverrides == (notify.Overrides{}) && *cli == (notify.Overrides{}) {
		return notify.Config{}, nil
	}
	envOverrides, err := notify.LoadEnvOverrides(os.LookupEnv)
	if err != nil {
		return notify.Config{}, err
	}

	resolved := configOverrides.Apply(notify.DefaultConfig())
	resolved = envOverrides.Apply(resolved)
	resolved = cli.Apply(resolved)
	if resolved.Slack.WebhookURL != "" && resolved.Slack.Trigger == notify.TriggerBreach ||
		resolved.Teams.WebhookURL != "" && resolved.Teams.Trigger == notify.TriggerBreach {
		return notify.Config{}, fmt.Errorf("dashboard has no threshold gating for the %q notification trigger. Use always, regression, or improvement", notify.TriggerBreach)
	}
	return resolved, nil
}

func dashboardNotificationTriggers(settings *dashboard.ConfigNotifications) (notify.Overrides, error) {
	overrides := notify.Overrides{}
	if settings == nil {
		return overrides, nil
	}

	for _, field := range []struct {
		name        string
		configured  *string
		destination **notify.Trigger
	}{
		{"on", settings.On, &overrides.GlobalTrigger},
		{"slack.on", settings.Slack.On, &overrides.SlackTrigger},
		{"teams.on", settings.Teams.On, &overrides.TeamsTrigger},
	} {
		if field.configured == nil {
			continue
		}
		value, err := notify.ParseTrigger(*field.configured)
		if err != nil {
			return notify.Overrides{}, fmt.Errorf("dashboard notifications.%s: %w", field.name, err)
		}
		*field.destination = &value
	}
	return overrides, nil
}

func (a *App) appendDashboardNotificationWarnings(ctx context.Context, warn func(string), resolved resolvedDashboardRequest, dashboardReport *dashboard.Report, analyses []dashboard.RepoAnalysis) {
	if !resolved.notifications.HasTargets() {
		return
	}

	summary := dashboardNotificationSummary(analyses)
	notifiedReport := report.Report{RepoPath: "dashboard", Summary: &summary}
	outcome := notify.Outcome{WasteIncreasePercent: dashboardReport.BaselineComparison.ComparableWasteIncrease()}
	warnings := a.Notify.Dispatch(ctx, resolved.notifications, notifiedReport, outcome)
	dashboardReport.SourceWarnings = append(dashboardReport.SourceWarnings, warnings...)
	if resolved.format != dashboard.FormatJSON && warn != nil {
		for _, warning := range warnings {
			warn(warning)
		}
	}
}

func dashboardNotificationSummary(analyses []dashboard.RepoAnalysis) report.Summary {
	var summary report.Summary
	for _, result := range analyses {
		if result.Err != nil {
			continue
		}
		repoSummary := result.Report.Summary
		if repoSummary == nil {
			repoSummary = report.ComputeSummary(result.Report.Dependencies)
		}
		if repoSummary == nil {
			continue
		}
		summary.DependencyCount += repoSummary.DependencyCount
		summary.UsedExportsCount += repoSummary.UsedExportsCount
		summary.TotalExportsCount += repoSummary.TotalExportsCount
	}
	if summary.TotalExportsCount > 0 {
		summary.UsedPercent = 100 * float64(summary.UsedExportsCount) / float64(summary.TotalExportsCount)
	}
	return summary
}

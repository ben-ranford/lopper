package report

import "github.com/ben-ranford/lopper/internal/report/render"

type Formatter struct{}

func NewFormatter() *Formatter {
	return &Formatter{}
}

func (f *Formatter) Format(report Report, format Format) (string, error) {
	var formatter render.Formatter
	return formatter.Format(report, render.Format(format))
}

// FormatTableView formats a table with caller-provided derived aggregates.
// It is for views that display a dependency page with summary data for a larger set.
func (f *Formatter) FormatTableView(report Report) (string, error) {
	var formatter render.Formatter
	return formatter.FormatTableView(report)
}

func CycloneDXVEXJustification(value string) string {
	return render.CycloneDXVEXJustification(value)
}

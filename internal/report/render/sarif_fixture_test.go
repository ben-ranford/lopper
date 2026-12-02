package render

import (
	"github.com/ben-ranford/lopper/internal/report/model"
)

func sampleSARIFReport() model.Report {
	wasteIncrease := 2.5
	return model.Report{
		SchemaVersion: "0.1.0",
		Dependencies: []model.DependencyReport{
			{
				Language: "js-ts",
				Name:     "lodash",
				UsedImports: []model.ImportUse{
					{
						Name:   "map",
						Module: "lodash/map",
						Locations: []model.Location{
							{File: "src/main.ts", Line: 12, Column: 4},
						},
					},
				},
				UnusedImports: []model.ImportUse{
					{
						Name:   "debounce",
						Module: "lodash",
						Locations: []model.Location{
							{File: "src/main.ts", Line: 3, Column: 1},
						},
					},
				},
				UnusedExports: []model.SymbolRef{
					{Name: "omit", Module: "lodash"},
				},
				RiskCues: []model.RiskCue{
					{Code: "dynamic-loader", Severity: "medium", Message: "dynamic module loading detected"},
				},
				Recommendations: []model.Recommendation{
					{Code: "prefer-subpath-imports", Priority: "high", Message: "switch to subpath imports"},
				},
			},
		},
		WasteIncreasePercent: &wasteIncrease,
	}
}

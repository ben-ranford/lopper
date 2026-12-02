package kotlinandroid

import "github.com/ben-ranford/lopper/internal/lang/shared"

func parseImports(content []byte, filePath, filePackage string, lookups dependencyLookups, result *scanResult) []importBinding {
	return parseSourceImports(shared.NewJVMSourceLines(content, filePath), filePackage, lookups, result)
}

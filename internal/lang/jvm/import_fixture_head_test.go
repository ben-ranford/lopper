package jvm

import "github.com/ben-ranford/lopper/internal/lang/shared"

func parseImports(content []byte, filePath, filePackage string, depPrefixes, depAliases map[string]string) []importBinding {
	return parseSourceImports(shared.NewJVMSourceLines(content, filePath), filePackage, depPrefixes, depAliases)
}

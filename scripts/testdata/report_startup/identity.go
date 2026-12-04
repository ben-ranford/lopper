package domain

func LopperQualificationIdentity() map[string]any {
	return map[string]any{
		"pypiPackageSeparatorRe": []string{pypiPackageSeparatorRe.String(), pypiPackageSeparatorRe.ReplaceAllString("My_.-Package", "-")},
		"purlTypeRe":             []any{purlTypeRe.String(), purlTypeRe.MatchString("npm"), purlTypeRe.MatchString("9npm")},
	}
}

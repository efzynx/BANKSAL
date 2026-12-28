package console

import (
	"net/http"
	"strconv"
	"strings"
)

func reqLang(r *http.Request) string {
	if r == nil {
		return "en"
	}
	return parseAcceptLanguage(r.Header.Get("Accept-Language"))
}

func parseAcceptLanguage(header string) string {
	header = strings.TrimSpace(header)
	if header == "" {
		return "en"
	}
	bestLang := "en"
	bestQ := -1.0
	for _, rawPart := range strings.Split(header, ",") {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			continue
		}
		tag := part
		q := 1.0
		if semi := strings.IndexByte(part, ';'); semi >= 0 {
			tag = strings.TrimSpace(part[:semi])
			for _, param := range strings.Split(part[semi+1:], ";") {
				kv := strings.SplitN(strings.TrimSpace(param), "=", 2)
				if len(kv) != 2 || !strings.EqualFold(strings.TrimSpace(kv[0]), "q") {
					continue
				}
				parsed, err := strconv.ParseFloat(strings.TrimSpace(kv[1]), 64)
				if err != nil || parsed < 0 || parsed > 1 {
					q = 0
				} else {
					q = parsed
				}
			}
		}
		if q <= 0 {
			continue
		}
		lower := strings.ToLower(tag)
		var matched string
		switch {
		case lower == "id" || strings.HasPrefix(lower, "id-"):
			matched = "id"
		case lower == "en" || strings.HasPrefix(lower, "en-"):
			matched = "en"
		default:
			continue
		}
		if q > bestQ {
			bestQ = q
			bestLang = matched
		}
	}
	return bestLang
}

func trReq(r *http.Request, en, id string) string {
	if reqLang(r) == "id" {
		return id
	}
	return en
}

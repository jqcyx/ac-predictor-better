package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"
)

const userscriptName = "ac-predictor-better.user.js"
const previousPagesScriptName = "ac-predictor-better-pages.user.js"

//go:embed userscripts/ac-predictor-better.user.js
var userscriptTemplate string

func normalizeBaseURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("use a base URL without credentials, query or fragment")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || ip.IsLoopback())) {
		return "", errors.New("use HTTPS for the base URL, or HTTP on loopback")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func renderUserscript(baseURL, name string) []byte {
	base, _ := json.Marshal(baseURL)
	displayName := "ac-predictor-better 中文版"
	if name == previousPagesScriptName {
		displayName = "ac-predictor-better Pages 中文版"
	}
	return []byte(strings.NewReplacer(
		`"__PREDICTOR_BASE_URL__"`, string(base),
		"__PREDICTOR_BASE_URL__", baseURL,
		"__PREDICTOR_SCRIPT_URL__", baseURL+"/"+name,
		"__PREDICTOR_DISPLAY_NAME__", displayName,
	).Replace(userscriptTemplate))
}

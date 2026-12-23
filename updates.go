package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	panelVersion = "1.3.8"
	releaseURL   = "https://api.github.com/repos/ShavaWalker/KeenFlow/releases/latest"
)

type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

func (p *panel) updateCheck() (obj, error) {
	result := obj{
		"current":   panelVersion,
		"url":       "https://github.com/ShavaWalker/KeenFlow/releases",
		"available": false,
	}
	if p.demo {
		return result, nil
	}
	client := &http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequest(http.MethodGet, releaseURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "KeenFlow/"+panelVersion)
	resp, err := client.Do(req)
	if err != nil {
		result["message"] = "Проверка обновлений недоступна: " + err.Error()
		return result, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		result["message"] = "Репозиторий обновлений пока недоступен"
		return result, nil
	}
	var release githubRelease
	if err = json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return nil, err
	}
	latest := strings.TrimPrefix(strings.TrimSpace(release.TagName), "v")
	if latest == "" {
		return nil, errors.New("GitHub не вернул версию релиза")
	}
	result["latest"] = latest
	if release.HTMLURL != "" {
		result["url"] = release.HTMLURL
	}
	result["available"] = latest != panelVersion
	if result["available"] == false {
		result["message"] = "Установлена последняя версия"
	}
	return result, nil
}

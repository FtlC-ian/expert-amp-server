package main

import (
	"fmt"
	"strings"
)

func loadWebPage() ([]byte, error) {
	shell, err := webFS.ReadFile("web/index.html")
	if err != nil {
		return nil, err
	}
	page := string(shell)
	for _, name := range []string{"panel", "operator", "classic", "glance", "strip"} {
		fragment, err := webFS.ReadFile("web/layouts/" + name + ".html")
		if err != nil {
			return nil, fmt.Errorf("load %s layout: %w", name, err)
		}
		page = strings.ReplaceAll(page, "<!-- layout:"+name+" -->", string(fragment))
	}
	return []byte(page), nil
}

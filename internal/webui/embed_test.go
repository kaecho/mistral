package webui

import (
	"bytes"
	"testing"
)

func TestConsoleHTMLEmbeddedAndSelfContained(t *testing.T) {
	t.Parallel()
	html := ConsoleHTML()
	if len(html) == 0 {
		t.Fatal("embedded console HTML is empty")
	}
	if !bytes.Contains(bytes.ToLower(html), []byte("<!doctype html>")) {
		t.Fatal("embedded console HTML missing <!DOCTYPE html>")
	}
}

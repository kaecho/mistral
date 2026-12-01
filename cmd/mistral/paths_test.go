package main

import (
	"path/filepath"
	"testing"
)

func TestConfigPathFromArgs(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"separated", []string{"-config", "/var/lib/cliproxyapi/app/config.yaml"}, "/var/lib/cliproxyapi/app/config.yaml"},
		{"long separated", []string{"--config", "/srv/cpa/config.yaml", "-debug"}, "/srv/cpa/config.yaml"},
		{"joined", []string{"--config=/srv/cpa/config.yaml"}, "/srv/cpa/config.yaml"},
		{"short joined", []string{"-config=/srv/cpa/config.yaml"}, "/srv/cpa/config.yaml"},
		{"empty joined", []string{"-config="}, ""},
		{"missing value", []string{"-config"}, ""},
		{"another flag follows", []string{"-config", "--debug"}, ""},
		{"absent", []string{"-debug", "-port", "8317"}, ""},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			if got := configPathFromArgs(item.args); got != item.want {
				t.Fatalf("configPathFromArgs(%v) = %q, want %q", item.args, got, item.want)
			}
		})
	}
}

func TestPluginDataDirFollowsConfigPath(t *testing.T) {
	previous := configPathOverride
	configPathOverride = filepath.Join("/var/lib/cliproxyapi/app", "config.yaml")
	defer func() { configPathOverride = previous }()

	want := filepath.Join("/var/lib/cliproxyapi/app", "plugin-data", "mistral")
	if got := pluginDataDir(); got != want {
		t.Fatalf("pluginDataDir = %q, want %q", got, want)
	}
	if got := requestLogPath(); got != filepath.Join(want, "requests.jsonl") {
		t.Fatalf("requestLogPath = %q", got)
	}
	if got := quotaCacheFilePath(); got != filepath.Join(want, "quota.json") {
		t.Fatalf("quotaCacheFilePath = %q", got)
	}
}

func TestQuotaCachePathOverride(t *testing.T) {
	previous := quotaCachePath
	quotaCachePath = "/tmp/elsewhere/quota.json"
	defer func() { quotaCachePath = previous }()

	if got := quotaCacheFilePath(); got != "/tmp/elsewhere/quota.json" {
		t.Fatalf("quotaCacheFilePath = %q", got)
	}
}

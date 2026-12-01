package main

import (
	"encoding/json"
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

func TestDeclaredSchemaVersionClampsToHost(t *testing.T) {
	previous := hostSchema.Load()
	defer hostSchema.Store(previous)

	cases := []struct {
		host uint32
		want uint32
	}{
		{0, legacySchemaVersion},
		{10, 10},
		{11, 11},
		{12, pluginSchemaVersion},
	}
	for _, item := range cases {
		hostSchema.Store(item.host)
		if got := declaredSchemaVersion(); got != item.want {
			t.Fatalf("host %d: declared %d, want %d", item.host, got, item.want)
		}
	}
	hostSchema.Store(10)
	if hostSupportsContextDone() {
		t.Fatal("schema 10 host must not be polled for context.done")
	}
	hostSchema.Store(11)
	if !hostSupportsContextDone() {
		t.Fatal("schema 11 host must expose context.done")
	}
}

// The registration reply must never claim a contract the host cannot read:
// CPA rejects a plugin whose schema_version is higher than its own, and that
// would take the whole provider offline on every host before v8.1.8.
func TestRegistrationSchemaMatchesHost(t *testing.T) {
	previous := hostSchema.Load()
	defer hostSchema.Store(previous)

	for _, host := range []uint32{10, 11} {
		hostSchema.Store(host)
		var wrapper struct {
			Result struct {
				SchemaVersion uint32 `json:"schema_version"`
			} `json:"result"`
		}
		raw := registrationJSON()
		if err := json.Unmarshal(raw, &wrapper); err != nil {
			t.Fatalf("decode registration: %v", err)
		}
		if wrapper.Result.SchemaVersion != host {
			t.Fatalf("host %d: registration claimed schema %d", host, wrapper.Result.SchemaVersion)
		}
	}
}

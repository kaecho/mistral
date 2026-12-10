package main

import "testing"

func TestPluginVersionAndShutdownLifecycle(t *testing.T) {
	if pluginVersion != "0.8.0" {
		t.Fatalf("pluginVersion = %q, want 0.8.0", pluginVersion)
	}
	rt := getRuntime()
	if rt == nil {
		t.Fatal("getRuntime returned nil")
	}
	cliproxyPluginShutdown()
}

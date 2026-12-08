package api

import "testing"

func TestNormalizeTimeAndTokens(t *testing.T) {
	prev := defaultSettings()
	prev.Pulse = &PulseConfig{URL: "http://192.168.1.x:7655", Token: "pulse-secret"} // legacy, migrated
	prev.Docker = []DockerEndpoint{{ID: "a", URL: "http://x:9380", Token: "docker-secret"}}

	st := prev.admin()
	if st.Pulse != nil || st.Docker[0].Token != tokenMask || !st.Docker[0].HasToken {
		t.Fatalf("admin view leaks or loses tokens: %+v", st)
	}
	if prev.Docker[0].Token != "docker-secret" {
		t.Fatal("admin() modified the stored settings")
	}
	if pub := prev.public(); pub.Pulse != nil || len(pub.Docker) != 0 {
		t.Fatalf("public view leaks: %+v", pub)
	}

	st.Appearance.TimeZone = "Europe/Vilnius"
	st.Appearance.TimeFormat = "12h"
	st.Appearance.DateFormat = "bogus"
	st.normalize(prev)
	if st.Pulse == nil || st.Pulse.Token != "pulse-secret" || st.Docker[0].Token != "docker-secret" || st.Docker[0].HasToken {
		t.Errorf("masked tokens not restored: %+v %+v", st.Pulse, st.Docker[0])
	}
	if st.Appearance.TimeZone != "Europe/Vilnius" || st.Appearance.TimeFormat != "12h" || st.Appearance.DateFormat != "long" {
		t.Errorf("time settings: %+v", st.Appearance)
	}

	st.Appearance.TimeZone = "Not/AZone"
	st.Appearance.TimeFormat = "25h"
	st.normalize(prev)
	if st.Appearance.TimeZone != "" || st.Appearance.TimeFormat != "" {
		t.Errorf("bad values kept: %+v", st.Appearance)
	}
}

func TestManageURLMigrationAndValidation(t *testing.T) {
	st := defaultSettings()
	st.Docker = []DockerEndpoint{
		{ID: "a", LegacyDockgeURL: "https://dockge.lan/"},
		{ID: "b", ManageURL: "javascript:alert(1)"},
		{ID: "c", ManageURL: " https://portainer.lan:9443 "},
	}
	st.normalize(defaultSettings())
	want := []string{"https://dockge.lan/compose/{stack}", "", "https://portainer.lan:9443"}
	for i, w := range want {
		if got := st.Docker[i].ManageURL; got != w || st.Docker[i].LegacyDockgeURL != "" {
			t.Errorf("endpoint %d: got %q (legacy %q), want %q", i, got, st.Docker[i].LegacyDockgeURL, w)
		}
	}
}

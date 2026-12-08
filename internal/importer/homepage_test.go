package importer

import "testing"

const services = `
- Infrastructure:
    - Proxmox:
        icon: proxmox.png
        href: https://pve.example.lan/
        description: Hypervisor
    - Floppy:
        icon: mdi-floppy-#f0d453
        href: https://floppy.example.lan/
        siteMonitor: https://floppy.example.lan/health
- Media:
    - Jellyfin:
        icon: jellyfin.svg
        href: http://10.0.0.5:8096
        target: _self
    - Arr:
        - Sonarr:
            icon: sonarr.png
            href: https://sonarr.example.lan
`

func TestServices(t *testing.T) {
	gs, err := Services([]byte(services))
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) != 3 {
		t.Fatalf("want 3 groups (incl. nested), got %d: %+v", len(gs), gs)
	}
	if gs[0].Name != "Infrastructure" || len(gs[0].Tiles) != 2 {
		t.Fatalf("bad first group: %+v", gs[0])
	}
	p := gs[0].Tiles[0]
	if p.Name != "Proxmox" || p.Icon != "proxmox" || p.URL != "https://pve.example.lan/" || p.Description != "Hypervisor" || !p.NewTab || !p.Ping {
		t.Errorf("bad proxmox tile: %+v", p)
	}
	f := gs[0].Tiles[1]
	if f.Icon != "mdi-floppy" || f.StatusURL != "https://floppy.example.lan/health" {
		t.Errorf("bad floppy tile: %+v", f)
	}
	if j := gs[1].Tiles[0]; j.Icon != "jellyfin" || j.NewTab {
		t.Errorf("bad jellyfin tile: %+v", j)
	}
	if gs[2].Name != "Media / Arr" || gs[2].Tiles[0].Name != "Sonarr" {
		t.Errorf("bad nested group: %+v", gs[2])
	}
}

func TestBookmarks(t *testing.T) {
	gs, err := Bookmarks([]byte(`
- Developer:
    - Github:
        - abbr: GH
          href: https://github.com/
- Social:
    - Reddit:
        - abbr: RE
          href: https://reddit.com/
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(gs) != 2 || gs[0].Tiles[0].Name != "Github" || gs[0].Tiles[0].URL != "https://github.com/" || gs[0].Tiles[0].Ping {
		t.Fatalf("bad bookmarks: %+v", gs)
	}
}

func TestNormalizeIcon(t *testing.T) {
	for in, want := range map[string]string{
		"homepage.png": "homepage", "si-github": "si-github", "https://x/y.png": "https://x/y.png",
		"/icons/a.png": "/icons/a.png", "": "", "mdi-tag-multiple-outline": "mdi-tag-multiple-outline",
	} {
		if got := NormalizeIcon(in); got != want {
			t.Errorf("NormalizeIcon(%q) = %q, want %q", in, got, want)
		}
	}
}

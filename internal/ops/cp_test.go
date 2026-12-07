package ops

import "testing"

func TestParseEndpoint(t *testing.T) {
	inv := func(name string) bool { return name == "prod-web" || name == "db" }

	cases := []struct {
		in     string
		remote bool
		host   string
		path   string
	}{
		{"./file.txt", false, "", "./file.txt"},
		{"/abs/path", false, "", "/abs/path"},
		{"C:\\Users\\x\\f.txt", false, "", "C:\\Users\\x\\f.txt"},
		{"C:/Users/x/f.txt", false, "", "C:/Users/x/f.txt"},
		{"prod-web:/tmp/a", true, "prod-web", "/tmp/a"},
		{"db:~/conf", true, "db", "~/conf"},
		{"nnight@10.0.0.5:/etc/hosts", true, "nnight@10.0.0.5", "/etc/hosts"},
		{"unknownhost:/tmp/x", true, "unknownhost", "/tmp/x"},
		// Not remote: relative path with a colon, unknown host with a
		// relative remote path (ambiguous — stays local like scp users
		// would expect when the host is not in the inventory).
		{"notes:2026.txt", false, "", "notes:2026.txt"},
		{"prod-web:relative.txt", true, "prod-web", "relative.txt"},
		{"x:", false, "", "x:"},
	}
	for _, c := range cases {
		got, err := parseEndpoint(c.in, inv)
		if err != nil {
			t.Errorf("parseEndpoint(%q): %v", c.in, err)
			continue
		}
		if got.remote != c.remote || got.host != c.host || got.path != c.path {
			t.Errorf("parseEndpoint(%q) = %+v, want remote=%v host=%q path=%q",
				c.in, got, c.remote, c.host, c.path)
		}
	}

	if _, err := parseEndpoint("   ", inv); err == nil {
		t.Error("want error for empty path")
	}
}

func TestSCPConnArgs(t *testing.T) {
	spec := Spec{Identity: "/k/id", Jump: "bastion", Port: 2222}
	got := scpConnArgs(spec)
	want := []string{"-i", "/k/id", "-J", "bastion", "-P", "2222"}
	if len(got) != len(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

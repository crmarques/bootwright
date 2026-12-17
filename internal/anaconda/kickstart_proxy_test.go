package anaconda

import (
	"strings"
	"testing"
)

func TestKickstartProxy(t *testing.T) {
	// Proves: OS-11, OS-12
	input := goldenBase()
	input.Subscription = &KickstartSubscription{Hostname: "sat.example.test", Release: "9", ContentBaseURL: "https://sat.example.test/pulp/content", Proxy: "http://proxy.example.test:3128"}
	input.Repositories = []Repository{
		{ID: "outside", BaseURL: "https://repo.example.test/x", Proxy: "http://proxy.example.test:3128"},
		{ID: "inside", BaseURL: "https://repo.internal.test/y"},
	}
	out, err := RenderKickstart(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--rhsm-baseurl=%s --proxy=http://proxy.example.test:3128\\n", "name=outside\nbaseurl=https://repo.example.test/x\nenabled=1\ngpgcheck=1\nproxy=http://proxy.example.test:3128\n", "name=inside\nbaseurl=https://repo.internal.test/y\nenabled=1\ngpgcheck=1\nproxy=\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, bad := range []string{"http://proxy.example.test:3128'; rm", "http://proxy.example.test:3128 --x", "http://p%s", "http://p$HOME"} {
		input.Subscription.Proxy = bad
		if _, err := RenderKickstart(input); err == nil {
			t.Errorf("rendered a registration proxy %q", bad)
		}
	}
	input.Subscription.Proxy = ""
	input.Repositories[0].Proxy = "http://p'x"
	if _, err := RenderKickstart(input); err == nil {
		t.Error("rendered a repository proxy with a quote")
	}
}

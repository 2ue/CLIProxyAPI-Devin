package providercaps

import (
	"sync"
	"testing"
)

func boolPointer(value bool) *bool { return &value }

func resetRegistry(t *testing.T) {
	t.Helper()
	Clear()
	t.Cleanup(Clear)
}

func TestRegisterNormalizesProviderKey(t *testing.T) {
	resetRegistry(t)
	profile, ok := Register(Profile{Provider: "  My-Provider ", DisplayName: "My Provider", Owner: "plugin-a", WebSearch: boolPointer(true)})
	if !ok {
		t.Fatal("Register() reported no effect")
	}
	if profile.Provider != "my-provider" {
		t.Fatalf("stored provider = %q, want my-provider", profile.Provider)
	}
	got, found := Lookup("MY-PROVIDER")
	if !found {
		t.Fatal("Lookup() missed a normalized key")
	}
	if got.DisplayName != "My Provider" || got.WebSearch == nil || !*got.WebSearch {
		t.Fatalf("Lookup() = %+v", got)
	}
}

func TestRegisterRejectsEmptyProvider(t *testing.T) {
	resetRegistry(t)
	if _, ok := Register(Profile{Provider: "   ", Owner: "plugin-a"}); ok {
		t.Fatal("Register() accepted an empty provider key")
	}
	if len(Snapshot()) != 0 {
		t.Fatalf("Snapshot() = %+v, want empty", Snapshot())
	}
}

func TestRegisterReplacesOnlySameOwnerOrHigherPriority(t *testing.T) {
	resetRegistry(t)
	Register(Profile{Provider: "shared", Owner: "host", Priority: 5, DisplayName: "host"})
	if _, ok := Register(Profile{Provider: "shared", Owner: "plugin-low", Priority: 1, DisplayName: "plugin-low"}); ok {
		t.Fatal("Register() let a lower-priority owner displace the incumbent")
	}
	if got, _ := Lookup("shared"); got.DisplayName != "host" {
		t.Fatalf("incumbent display name = %q, want host", got.DisplayName)
	}
	if _, ok := Register(Profile{Provider: "shared", Owner: "plugin-high", Priority: 9, DisplayName: "plugin-high"}); !ok {
		t.Fatal("Register() ignored a higher-priority owner")
	}
	if got, _ := Lookup("shared"); got.DisplayName != "plugin-high" || got.Owner != "plugin-high" {
		t.Fatalf("winner = %+v, want plugin-high", got)
	}
	if _, ok := Register(Profile{Provider: "shared", Owner: "plugin-high", Priority: 9, DisplayName: "reconfigured"}); !ok {
		t.Fatal("Register() ignored a same-owner reconfigure")
	}
	if got, _ := Lookup("shared"); got.DisplayName != "reconfigured" {
		t.Fatalf("reconfigured display name = %q", got.DisplayName)
	}
}

func TestRegisterProfilesAppliesOwnerAndPriority(t *testing.T) {
	resetRegistry(t)
	applied := RegisterProfiles("plugin-a", 7, []Profile{
		{Provider: "one", WebSearch: boolPointer(true)},
		{Provider: "two"},
		{Provider: ""},
	})
	if applied != 2 {
		t.Fatalf("RegisterProfiles() applied = %d, want 2", applied)
	}
	profiles := Snapshot()
	if len(profiles) != 2 {
		t.Fatalf("Snapshot() len = %d, want 2", len(profiles))
	}
	for _, profile := range profiles {
		if profile.Owner != "plugin-a" || profile.Priority != 7 {
			t.Fatalf("profile = %+v, want owner plugin-a priority 7", profile)
		}
	}
}

func TestUnregisterOwnerLeavesOtherOwners(t *testing.T) {
	resetRegistry(t)
	RegisterProfiles("plugin-a", 1, []Profile{{Provider: "one"}, {Provider: "two"}})
	RegisterProfiles("plugin-b", 1, []Profile{{Provider: "three"}})
	UnregisterOwner("plugin-a")
	if _, found := Lookup("one"); found {
		t.Fatal("Lookup(one) found a profile after UnregisterOwner")
	}
	if _, found := Lookup("three"); !found {
		t.Fatal("UnregisterOwner removed another owner's profile")
	}
	UnregisterOwner("")
	if _, found := Lookup("three"); !found {
		t.Fatal("UnregisterOwner(\"\") removed a profile")
	}
}

func TestClearPluginProfilesKeepsHostOwnedProfiles(t *testing.T) {
	resetRegistry(t)
	Register(Profile{Provider: "host-owned", DisplayName: "host"})
	RegisterProfiles("plugin-a", 1, []Profile{{Provider: "plugin-owned"}})
	ClearPluginProfiles()
	if _, found := Lookup("host-owned"); !found {
		t.Fatal("ClearPluginProfiles removed a host-owned profile")
	}
	if _, found := Lookup("plugin-owned"); found {
		t.Fatal("ClearPluginProfiles kept a plugin-owned profile")
	}
}

func TestWebSearchSupportIsIsolatedFromCallers(t *testing.T) {
	resetRegistry(t)
	RegisterProfiles("plugin-a", 1, []Profile{{Provider: "searchable", WebSearch: boolPointer(true)}})
	support := WebSearchSupport("searchable")
	if support == nil || !*support {
		t.Fatalf("WebSearchSupport() = %v, want true", support)
	}
	*support = false
	if again := WebSearchSupport("searchable"); again == nil || !*again {
		t.Fatalf("WebSearchSupport() leaked registry state: %v", again)
	}
	if unknown := WebSearchSupport("missing"); unknown != nil {
		t.Fatalf("WebSearchSupport(missing) = %v, want nil", unknown)
	}
}

func TestSnapshotIsSortedByProvider(t *testing.T) {
	resetRegistry(t)
	RegisterProfiles("plugin-a", 1, []Profile{{Provider: "zeta"}, {Provider: "alpha"}, {Provider: "mid"}})
	profiles := Snapshot()
	if len(profiles) != 3 {
		t.Fatalf("Snapshot() len = %d, want 3", len(profiles))
	}
	want := []string{"alpha", "mid", "zeta"}
	for i, profile := range profiles {
		if profile.Provider != want[i] {
			t.Fatalf("Snapshot()[%d] = %q, want %q", i, profile.Provider, want[i])
		}
	}
}

func TestConcurrentRegisterAndLookup(t *testing.T) {
	resetRegistry(t)
	var group sync.WaitGroup
	for index := 0; index < 8; index++ {
		group.Add(1)
		go func(worker int) {
			defer group.Done()
			owner := "plugin-" + string(rune('a'+worker))
			for round := 0; round < 50; round++ {
				RegisterProfiles(owner, 1, []Profile{{Provider: "shared"}, {Provider: owner}})
				Lookup("shared")
				WebSearchSupport(owner)
				Snapshot()
			}
		}(index)
	}
	group.Wait()
	if _, found := Lookup("shared"); !found {
		t.Fatal("Lookup(shared) missing after concurrent writes")
	}
}

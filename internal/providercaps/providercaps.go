// Package providercaps holds runtime provider capability profiles declared by
// host integrations and plugins.
//
// Consumers that would otherwise enumerate provider names in a switch statement
// read this registry instead, so a plugin provider is described by data rather
// than by host source code. Built-in providers keep their compiled behaviour and
// are not registered here: the registry is consulted only where the built-in
// switch has no answer.
package providercaps

import (
	"sort"
	"strings"
	"sync"
)

// Profile describes one provider key to the host.
type Profile struct {
	// Provider is the provider key, matched case-insensitively.
	Provider string
	// DisplayName is the user-facing label for management surfaces.
	DisplayName string
	// WebSearch reports whether the provider path supports native web search.
	// Nil means the host keeps treating the capability as unknown.
	WebSearch *bool
	// Owner is the registering plugin id, or empty for a host-owned profile.
	Owner string
	// Priority breaks ties between owners; the higher value wins.
	Priority int
}

type registry struct {
	mu         sync.RWMutex
	byProvider map[string]Profile
}

var profiles = &registry{byProvider: make(map[string]Profile)}

// NormalizeProvider canonicalizes a provider key for registry lookups.
func NormalizeProvider(provider string) string {
	return strings.ToLower(strings.TrimSpace(provider))
}

// Register stores one provider profile and reports whether it took effect.
//
// A registration replaces an existing profile when it comes from the same owner
// (a reconfigure re-registers the same provider) or when its priority is not
// lower than the incumbent's. Lower-priority registrations from other owners are
// ignored so a plugin cannot displace a host-owned or higher-priority profile.
func Register(profile Profile) (Profile, bool) {
	provider := NormalizeProvider(profile.Provider)
	if provider == "" {
		return Profile{}, false
	}
	stored := profile
	stored.Provider = provider
	stored.Owner = strings.TrimSpace(stored.Owner)
	stored.WebSearch = cloneBool(profile.WebSearch)

	profiles.mu.Lock()
	defer profiles.mu.Unlock()
	if existing, exists := profiles.byProvider[provider]; exists {
		if existing.Owner != stored.Owner && stored.Priority < existing.Priority {
			return existing, false
		}
	}
	profiles.byProvider[provider] = stored
	return stored, true
}

// RegisterProfiles stores every profile in list under one owner and priority.
// It returns the number of profiles that took effect.
func RegisterProfiles(owner string, priority int, list []Profile) int {
	applied := 0
	for _, profile := range list {
		profile.Owner = owner
		profile.Priority = priority
		if _, ok := Register(profile); ok {
			applied++
		}
	}
	return applied
}

// UnregisterOwner removes every profile registered by owner.
func UnregisterOwner(owner string) {
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return
	}
	profiles.mu.Lock()
	defer profiles.mu.Unlock()
	for provider, profile := range profiles.byProvider {
		if profile.Owner == owner {
			delete(profiles.byProvider, provider)
		}
	}
}

// ClearPluginProfiles removes every plugin-owned profile and keeps host-owned
// ones. Capability refreshes call it before re-registering active plugins.
func ClearPluginProfiles() {
	profiles.mu.Lock()
	defer profiles.mu.Unlock()
	for provider, profile := range profiles.byProvider {
		if profile.Owner != "" {
			delete(profiles.byProvider, provider)
		}
	}
}

// Clear removes every profile, including host-owned ones.
func Clear() {
	profiles.mu.Lock()
	defer profiles.mu.Unlock()
	profiles.byProvider = make(map[string]Profile)
}

// Lookup returns the profile registered for provider.
func Lookup(provider string) (Profile, bool) {
	provider = NormalizeProvider(provider)
	if provider == "" {
		return Profile{}, false
	}
	profiles.mu.RLock()
	defer profiles.mu.RUnlock()
	profile, ok := profiles.byProvider[provider]
	if !ok {
		return Profile{}, false
	}
	profile.WebSearch = cloneBool(profile.WebSearch)
	return profile, true
}

// WebSearchSupport returns the declared web search capability for provider, or
// nil when no profile declares one.
func WebSearchSupport(provider string) *bool {
	profile, ok := Lookup(provider)
	if !ok {
		return nil
	}
	return cloneBool(profile.WebSearch)
}

// Snapshot returns every profile ordered by provider key.
func Snapshot() []Profile {
	profiles.mu.RLock()
	defer profiles.mu.RUnlock()
	out := make([]Profile, 0, len(profiles.byProvider))
	for _, profile := range profiles.byProvider {
		profile.WebSearch = cloneBool(profile.WebSearch)
		out = append(out, profile)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Provider < out[j].Provider })
	return out
}

func cloneBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

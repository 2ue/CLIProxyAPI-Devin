package pluginhost

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	coreusage "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
)

// stressSink counts usage records without dropping any, so accounting can be
// asserted exactly under load.
type stressSink struct {
	mu          sync.Mutex
	records     int
	failures    int
	totalInput  int64
	totalOutput int64
	perAuth     map[string]int
}

func newStressSink() *stressSink {
	return &stressSink{perAuth: make(map[string]int)}
}

func (s *stressSink) HandleUsage(_ context.Context, record coreusage.Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records++
	if record.Failed {
		s.failures++
	}
	s.totalInput += record.Detail.InputTokens
	s.totalOutput += record.Detail.OutputTokens
	s.perAuth[record.AuthID]++
}

func (s *stressSink) snapshot() (records, failures int, input, output int64, perAuth map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := make(map[string]int, len(s.perAuth))
	for key, value := range s.perAuth {
		copied[key] = value
	}
	return s.records, s.failures, s.totalInput, s.totalOutput, copied
}

// registerStressSink installs a lossless usage sink for the scenario provider.
func registerStressSink(t *testing.T) *stressSink {
	t.Helper()
	sink := newStressSink()
	name := fmt.Sprintf("stress-sink-%d", time.Now().UnixNano())
	coreusage.RegisterNamedPlugin(name, sink)
	t.Cleanup(func() {
		coreusage.RegisterNamedPlugin(name, noopUsagePlugin{})
	})
	return sink
}

func (h *scenarioHarness) setReply(reply func(apiKey string, attempt int, streaming bool) scenarioReply) {
	h.upstream.mu.Lock()
	h.upstream.reply = reply
	h.upstream.mu.Unlock()
}

// setCooldown rewrites a credential's quota window, which is how a long outage
// and its recovery are modelled without wall-clock waiting.
func (h *scenarioHarness) setCooldown(authID, reason string, recoverAt time.Time) {
	h.t.Helper()
	auth, ok := h.manager.GetByID(authID)
	if !ok || auth == nil {
		h.t.Fatalf("auth %s is missing", authID)
	}
	attributes := map[string]string{"api_key": auth.Attributes["api_key"], "base_url": auth.Attributes["base_url"]}
	replacement := &coreauth.Auth{
		ID:         authID,
		Provider:   scenarioProvider,
		Status:     coreauth.StatusActive,
		FileName:   authID + ".json",
		Attributes: attributes,
		Quota: coreauth.QuotaState{
			Exceeded:      reason != "",
			Reason:        reason,
			NextRecoverAt: recoverAt,
			ObservedAt:    time.Now(),
		},
	}
	if _, errRegister := h.manager.Register(context.Background(), replacement); errRegister != nil {
		h.t.Fatalf("re-register auth %s: %v", authID, errRegister)
	}
}

func (h *scenarioHarness) concurrent(requests int) (success, failure int, firstErr error) {
	var succeeded atomic.Int64
	var failed atomic.Int64
	var once sync.Once
	var captured error
	var group sync.WaitGroup
	for index := 0; index < requests; index++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if _, errExecute := h.execute("stress"); errExecute != nil {
				failed.Add(1)
				once.Do(func() { captured = errExecute })
				return
			}
			succeeded.Add(1)
		}()
	}
	group.Wait()
	return int(succeeded.Load()), int(failed.Load()), captured
}

func waitForGoroutines(t *testing.T, baseline int, tolerance int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= baseline+tolerance {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("goroutines did not settle: baseline=%d now=%d", baseline, runtime.NumGoroutine())
}

func TestProviderPluginStressSustainedHighConcurrency(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			return scenarioReply{promptTokens: 7, completionTokens: 3}
		},
	})
	sink := registerStressSink(t)
	baselineGoroutines := runtime.NumGoroutine()

	const waves = 3
	const perWave = 120
	for wave := 0; wave < waves; wave++ {
		success, failure, firstErr := harness.concurrent(perWave)
		if failure != 0 || success != perWave {
			t.Fatalf("wave %d: success=%d failure=%d first error=%v", wave, success, failure, firstErr)
		}
	}

	total := waves * perWave
	attempts := harness.upstream.attempts()
	if len(attempts) != total {
		t.Fatalf("upstream attempts = %d, want %d", len(attempts), total)
	}
	byKey := map[string]int{}
	for _, key := range attempts {
		byKey[key]++
	}
	if byKey["key-a"] < total/2-10 || byKey["key-b"] < total/2-10 {
		t.Fatalf("load distribution = %v, want both credentials used evenly", byKey)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		records, _, _, _, _ := sink.snapshot()
		if records >= total {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	records, failures, input, output, _ := sink.snapshot()
	if records != total {
		t.Fatalf("usage records = %d, want %d", records, total)
	}
	if failures != 0 {
		t.Fatalf("failed usage records = %d, want 0", failures)
	}
	if input != int64(7*total) || output != int64(3*total) {
		t.Fatalf("accounting = %d/%d, want %d/%d", input, output, 7*total, 3*total)
	}
	waitForGoroutines(t, baselineGoroutines, 20)
}

func TestProviderPluginStressPersistentOutageFailsFastThenRecovers(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(apiKey string, _ int, _ bool) scenarioReply {
			if apiKey == "key-a" {
				return scenarioReply{status: http.StatusTooManyRequests}
			}
			return scenarioReply{status: http.StatusInternalServerError}
		},
	})
	sink := registerStressSink(t)
	baselineGoroutines := runtime.NumGoroutine()

	started := time.Now()
	success, failure, firstErr := harness.concurrent(100)
	elapsed := time.Since(started)
	if success != 0 || failure != 100 {
		t.Fatalf("success=%d failure=%d, want every request to fail", success, failure)
	}
	if firstErr == nil {
		t.Fatal("failed requests carried no error")
	}
	if elapsed > 20*time.Second {
		t.Fatalf("an outage took %s to answer %d requests, want fast failure", elapsed, 100)
	}

	// A second wave must fail just as fast: the outage persisted, and no retry
	// storm is allowed to build up while it does.
	started = time.Now()
	success, failure, _ = harness.concurrent(100)
	if success != 0 || failure != 100 {
		t.Fatalf("second wave: success=%d failure=%d", success, failure)
	}
	if elapsedRetry := time.Since(started); elapsedRetry > 20*time.Second {
		t.Fatalf("second outage wave took %s", elapsedRetry)
	}

	records, failures, _, _, _ := sink.snapshot()
	if failures == 0 {
		t.Fatalf("usage records = %d, none marked failed", records)
	}

	// Recovery: the moment the upstream heals, the same credentials serve again.
	harness.setReply(func(string, int, bool) scenarioReply {
		return scenarioReply{promptTokens: 1, completionTokens: 1}
	})
	if _, errExecute := harness.execute("recovered"); errExecute != nil {
		t.Fatalf("provider did not recover with the upstream: %v", errExecute)
	}
	waitForGoroutines(t, baselineGoroutines, 20)
}

func TestProviderPluginStressThirtyMinuteOutageThenRecovery(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			return scenarioReply{promptTokens: 2, completionTokens: 1}
		},
	})

	recoverAt := time.Now().Add(30 * time.Minute)
	for _, authID := range harness.authIDs {
		harness.setCooldown(authID, "credential_quota", recoverAt)
	}

	before := len(harness.upstream.attempts())
	success, failure, firstErr := harness.concurrent(40)
	if success != 0 || failure != 40 {
		t.Fatalf("success=%d failure=%d, want every request refused while cooled", success, failure)
	}
	if firstErr == nil {
		t.Fatal("refused requests carried no error")
	}
	if hits := len(harness.upstream.attempts()) - before; hits != 0 {
		t.Fatalf("upstream hits during cooldown = %d, want 0 (requests must not reach a cooled credential)", hits)
	}
	for _, authID := range harness.authIDs {
		if quota := harness.authQuota(authID); !quota.Exceeded || quota.NextRecoverAt.Before(recoverAt.Add(-time.Second)) {
			t.Fatalf("cooldown for %s = %+v, want it held for the whole window", authID, quota)
		}
	}

	// The window closes: credentials recover and traffic returns immediately.
	for _, authID := range harness.authIDs {
		harness.setCooldown(authID, "", time.Time{})
	}
	if _, errExecute := harness.execute("after thirty minutes"); errExecute != nil {
		t.Fatalf("request after recovery failed: %v", errExecute)
	}
	if hits := len(harness.upstream.attempts()) - before; hits < 1 {
		t.Fatalf("upstream hits after recovery = %d, want at least one", hits)
	}
}

func TestProviderPluginStressSuddenBurstThenSustained(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			return scenarioReply{promptTokens: 3, completionTokens: 2}
		},
	})
	sink := registerStressSink(t)

	if _, errWarm := harness.execute("warm"); errWarm != nil {
		t.Fatalf("warmup failed: %v", errWarm)
	}
	success, failure, firstErr := harness.concurrent(200)
	if failure != 0 || success != 200 {
		t.Fatalf("burst: success=%d failure=%d first error=%v", success, failure, firstErr)
	}
	for round := 0; round < 3; round++ {
		if _, errExecute := harness.execute("sustained"); errExecute != nil {
			t.Fatalf("sustained round %d failed: %v", round, errExecute)
		}
	}

	expected := 204
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		records, _, _, _, _ := sink.snapshot()
		if records >= expected {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if records, _, input, output, _ := sink.snapshot(); records != expected || input != int64(3*expected) || output != int64(2*expected) {
		t.Fatalf("accounting under burst = records %d input %d output %d, want %d/%d/%d",
			records, input, output, expected, 3*expected, 2*expected)
	}
}

func TestProviderPluginStressPartialDegradationUnderLoad(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(apiKey string, _ int, _ bool) scenarioReply {
			if apiKey == "key-a" {
				return scenarioReply{status: http.StatusTooManyRequests}
			}
			return scenarioReply{promptTokens: 4, completionTokens: 1}
		},
	})

	success, failure, firstErr := harness.concurrent(150)
	if failure != 0 || success != 150 {
		t.Fatalf("success=%d failure=%d first error=%v", success, failure, firstErr)
	}
	byKey := map[string]int{}
	for _, key := range harness.upstream.attempts() {
		byKey[key]++
	}
	if byKey["key-b"] < 145 {
		t.Fatalf("healthy credential served %d of 150, want nearly all: %v", byKey["key-b"], byKey)
	}
	// Every in-flight request was dispatched before the first refusal landed, so
	// the degraded credential may still appear inside the burst; what matters is
	// that the cooldown then takes effect for everything after it.
	if quota := harness.authQuota(harness.authIDs[0]); quota.Reason == "" {
		t.Fatalf("degraded credential was not cooled: %+v", quota)
	}
	before := len(harness.upstream.attempts())
	if _, errExecute := harness.execute("after degradation"); errExecute != nil {
		t.Fatalf("request after degradation failed: %v", errExecute)
	}
	tail := harness.upstream.attempts()[before:]
	if len(tail) != 1 || tail[0] != "key-b" {
		t.Fatalf("attempts after degradation = %v, want a single healthy-credential attempt", tail)
	}
}

func TestProviderPluginStressPanicUnderLoadFusesOnce(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			return scenarioReply{promptTokens: 1, completionTokens: 1}
		},
	})
	baselineGoroutines := runtime.NumGoroutine()
	harness.executor.panicOnExecute = true

	success, failure, firstErr := harness.concurrent(60)
	if success != 0 || failure != 60 {
		t.Fatalf("success=%d failure=%d, want every request to fail cleanly", success, failure)
	}
	if firstErr == nil {
		t.Fatal("requests that hit the panic reported no error")
	}
	if !harness.host.isPluginFused(scenarioPluginID) {
		t.Fatal("plugin was not fused under load")
	}
	// A fused plugin must not be re-entered: later requests fail without touching
	// the executor again.
	harness.executor.panicOnExecute = false
	before := len(harness.upstream.attempts())
	if _, errExecute := harness.execute("after chaos"); errExecute == nil {
		t.Fatal("fused plugin served a later request")
	}
	if hits := len(harness.upstream.attempts()) - before; hits != 0 {
		t.Fatalf("fused plugin still reached the upstream %d times", hits)
	}
	waitForGoroutines(t, baselineGoroutines, 20)
}

func TestProviderPluginStressSlowUpstreamUnderConcurrency(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			// A slow provider must not be cut off by the host: no timeout is
			// applied once the upstream connection is established.
			time.Sleep(15 * time.Millisecond)
			return scenarioReply{promptTokens: 1, completionTokens: 1}
		},
	})

	started := time.Now()
	success, failure, firstErr := harness.concurrent(80)
	if failure != 0 || success != 80 {
		t.Fatalf("success=%d failure=%d first error=%v", success, failure, firstErr)
	}
	if elapsed := time.Since(started); elapsed > 30*time.Second {
		t.Fatalf("slow upstream took %s", elapsed)
	}
}

func TestProviderPluginStressCoolingCyclesUnderLoad(t *testing.T) {
	var coolKey atomic.Bool
	coolKey.Store(true)
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(apiKey string, _ int, _ bool) scenarioReply {
			if apiKey == "key-a" && coolKey.Load() {
				return scenarioReply{status: http.StatusTooManyRequests}
			}
			return scenarioReply{promptTokens: 1, completionTokens: 1}
		},
	})

	success, failure, firstErr := harness.concurrent(60)
	if failure != 0 || success != 60 {
		t.Fatalf("first cycle: success=%d failure=%d first error=%v", success, failure, firstErr)
	}

	// Let the cooled credential return, then cool it again while traffic flows.
	for cycle := 0; cycle < 3; cycle++ {
		coolKey.Store(false)
		for _, authID := range harness.authIDs {
			harness.setCooldown(authID, "", time.Time{})
		}
		if success, failure, _ := harness.concurrent(20); failure != 0 || success != 20 {
			t.Fatalf("cycle %d recovery: success=%d failure=%d", cycle, success, failure)
		}
		coolKey.Store(true)
		if success, failure, _ := harness.concurrent(20); failure != 0 || success != 20 {
			t.Fatalf("cycle %d cooling: success=%d failure=%d", cycle, success, failure)
		}
	}
}

func TestProviderPluginStressRefusedRequestsAreClassified(t *testing.T) {
	harness := newScenarioHarness(t, scenarioOptions{
		reply: func(string, int, bool) scenarioReply {
			return scenarioReply{status: http.StatusTooManyRequests}
		},
	})
	_, failure, firstErr := harness.concurrent(30)
	if failure != 30 {
		t.Fatalf("failure = %d, want 30", failure)
	}
	var scoped interface{ IsCredentialScoped() bool }
	if !errors.As(firstErr, &scoped) || !scoped.IsCredentialScoped() {
		t.Fatalf("refusal = %T %v, want a credential-scoped classification", firstErr, firstErr)
	}
}

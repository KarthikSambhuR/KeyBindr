package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"
)

type sentAction struct {
	vk       uint16
	up       bool
	isCombo  bool
	comboVKs []uint16
}

type mockSink struct {
	actions   []sentAction
	armedMs   uint32
	timerArm  int
	timerStop int
}

func (m *mockSink) SendKey(vk uint16, scan uint16, extended bool, up bool) {
	m.actions = append(m.actions, sentAction{vk: vk, up: up})
}

func (m *mockSink) SendCombo(specs []KeySpec) {
	vks := make([]uint16, len(specs))
	for i, s := range specs {
		vks[i] = s.VK
	}
	m.actions = append(m.actions, sentAction{isCombo: true, comboVKs: vks})
}

func (m *mockSink) ArmTimer(ms uint32) {
	m.armedMs = ms
	m.timerArm++
}

func (m *mockSink) CancelTimer() {
	m.timerStop++
}

func TestWin32InputStructSize(t *testing.T) {
	if got := unsafe.Sizeof(INPUT{}); got != 40 {
		t.Fatalf("expected sizeof(INPUT) == 40 on amd64, got %d", got)
	}
}

func TestImmediateAppsKey(t *testing.T) {
	rules, err := ParseMappings(map[string]string{
		"apps": "alt+space",
	})
	if err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{}
	eng := NewEngine(rules, DefaultSettings(), sink)
	now := time.Now()

	// Apps down -> immediately swallowed, alt+space fired, no timer armed.
	if !eng.HandleEvent(KeyEvent{VK: VK_APPS, Now: now}) {
		t.Fatal("expected apps keydown to be discarded")
	}
	if sink.timerArm != 0 {
		t.Fatalf("expected 0 timers armed for immediate apps rule, got %d", sink.timerArm)
	}
	if len(sink.actions) != 1 || !sink.actions[0].isCombo {
		t.Fatalf("expected 1 combo action, got %+v", sink.actions)
	}

	// Apps up -> discarded.
	if !eng.HandleEvent(KeyEvent{VK: VK_APPS, IsUp: true, Now: now.Add(20 * time.Millisecond)}) {
		t.Fatal("expected apps keyup to be discarded")
	}
}

func TestCopilotKeyWithin50Ms(t *testing.T) {
	rules, err := ParseMappings(map[string]string{
		"copilot": "ctrl+shift+esc",
		"apps":    "alt+space",
	})
	if err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{}
	eng := NewEngine(rules, DefaultSettings(), sink)
	t0 := time.Now()

	if !eng.HandleEvent(KeyEvent{VK: VK_LWIN, Now: t0}) {
		t.Fatal("expected LWin to be buffered")
	}
	if sink.armedMs != 50 {
		t.Fatalf("expected 50ms copilot timer, got %d", sink.armedMs)
	}
	if !eng.HandleEvent(KeyEvent{VK: VK_LSHIFT, Now: t0.Add(5 * time.Millisecond)}) {
		t.Fatal("expected LShift to be buffered")
	}
	if !eng.HandleEvent(KeyEvent{VK: VK_F23, Now: t0.Add(10 * time.Millisecond)}) {
		t.Fatal("expected F23 to be discarded")
	}

	if len(sink.actions) != 1 || !sink.actions[0].isCombo {
		t.Fatalf("expected copilot target combo to fire, got %+v", sink.actions)
	}

	// Real key-ups must all be discarded.
	for _, vk := range []uint16{VK_F23, VK_LSHIFT, VK_LWIN} {
		if !eng.HandleEvent(KeyEvent{VK: vk, IsUp: true, Now: t0.Add(40 * time.Millisecond)}) {
			t.Fatalf("expected keyup for %x to be discarded", vk)
		}
	}
}

func TestCopilotKeyOver50MsFallsBackToNormal(t *testing.T) {
	rules, err := ParseMappings(map[string]string{
		"copilot": "ctrl+shift+esc",
	})
	if err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{}
	eng := NewEngine(rules, DefaultSettings(), sink)
	t0 := time.Now()

	eng.HandleEvent(KeyEvent{VK: VK_LWIN, Now: t0})
	eng.HandleEvent(KeyEvent{VK: VK_LSHIFT, Now: t0.Add(5 * time.Millisecond)})
	// F23 arrives after 60ms (> 50ms) -> not copilot; LWin + LShift flushed normally.
	if eng.HandleEvent(KeyEvent{VK: VK_F23, Now: t0.Add(60 * time.Millisecond)}) {
		t.Fatal("expected F23 after >50ms to pass through normally")
	}
	if len(sink.actions) != 2 || sink.actions[0].vk != VK_LWIN || sink.actions[1].vk != VK_LSHIFT {
		t.Fatalf("expected LWin and LShift to flush normally, got %+v", sink.actions)
	}
}

func TestGeneralComboFastUnder100Ms(t *testing.T) {
	rules, err := ParseMappings(map[string]string{
		"ctrl+shift+z+y+4": "f13",
	})
	if err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{}
	eng := NewEngine(rules, DefaultSettings(), sink)
	t0 := time.Now()

	keys := []uint16{VK_LCONTROL, VK_LSHIFT, 'Z', 'Y', '4'}
	for i, vk := range keys {
		if !eng.HandleEvent(KeyEvent{VK: vk, Now: t0.Add(time.Duration(i*20) * time.Millisecond)}) {
			t.Fatalf("expected key %x to be buffered/discarded", vk)
		}
	}

	// Only f13 combo should have been sent (no leaked keydowns or synthetic keyups).
	if len(sink.actions) != 1 || !sink.actions[0].isCombo || sink.actions[0].comboVKs[0] != 0x7C {
		t.Fatalf("expected single f13 combo action, got %+v", sink.actions)
	}

	// Lifting all 5 keys discards their real key-ups.
	for _, vk := range keys {
		if !eng.HandleEvent(KeyEvent{VK: vk, IsUp: true, Now: t0.Add(150 * time.Millisecond)}) {
			t.Fatalf("expected real keyup for %x to be discarded", vk)
		}
	}
}

func TestGeneralComboSlowOver100MsRetroactiveRelease(t *testing.T) {
	rules, err := ParseMappings(map[string]string{
		"ctrl+shift+z+y+4": "f13",
	})
	if err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{}
	eng := NewEngine(rules, DefaultSettings(), sink)
	t0 := time.Now()

	// Press ctrl, wait >100ms -> timer flushes ctrl down to OS.
	eng.HandleEvent(KeyEvent{VK: VK_LCONTROL, Now: t0})
	eng.OnTimer()
	// Press shift, wait >100ms -> timer flushes shift down to OS.
	eng.HandleEvent(KeyEvent{VK: VK_LSHIFT, Now: t0.Add(120 * time.Millisecond)})
	eng.OnTimer()
	// Press z, wait >100ms -> timer flushes z down.
	eng.HandleEvent(KeyEvent{VK: 'Z', Now: t0.Add(240 * time.Millisecond)})
	eng.OnTimer()
	// Press y, wait >100ms -> timer flushes y down.
	eng.HandleEvent(KeyEvent{VK: 'Y', Now: t0.Add(360 * time.Millisecond)})
	eng.OnTimer()

	// Now press 4 -> completes combo! Should send synthetic key-ups for Y, Z, LShift, LCtrl,
	// discard 4, and fire f13!
	if !eng.HandleEvent(KeyEvent{VK: '4', Now: t0.Add(480 * time.Millisecond)}) {
		t.Fatal("expected completing key '4' to be discarded")
	}

	// Expected sequence: 4 downs (ctrl, shift, Z, Y), then 4 synthetic ups (Y, Z, shift, ctrl), then f13 combo.
	if len(sink.actions) != 9 {
		t.Fatalf("expected 9 actions, got %d: %+v", len(sink.actions), sink.actions)
	}
	expectedUps := []uint16{'Y', 'Z', VK_LSHIFT, VK_LCONTROL}
	for i, vk := range expectedUps {
		act := sink.actions[4+i]
		if !act.up || act.vk != vk {
			t.Fatalf("action %d: expected synthetic keyup for %x, got %+v", 4+i, vk, act)
		}
	}
	if !sink.actions[8].isCombo || sink.actions[8].comboVKs[0] != 0x7C {
		t.Fatalf("expected f13 combo last, got %+v", sink.actions[8])
	}

	// Real key-ups for all 5 keys must be discarded.
	for _, vk := range []uint16{'4', 'Y', 'Z', VK_LSHIFT, VK_LCONTROL} {
		if !eng.HandleEvent(KeyEvent{VK: vk, IsUp: true, Now: t0.Add(520 * time.Millisecond)}) {
			t.Fatalf("expected real keyup for %x to be discarded", vk)
		}
	}
}

func TestModifierOnlyCombo(t *testing.T) {
	rules, err := ParseMappings(map[string]string{
		"lctrl+lshift": "alt+space",
	})
	if err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{}
	eng := NewEngine(rules, DefaultSettings(), sink)
	t0 := time.Now()

	if !eng.HandleEvent(KeyEvent{VK: VK_LCONTROL, Now: t0}) {
		t.Fatal("expected lctrl buffered")
	}
	if !eng.HandleEvent(KeyEvent{VK: VK_LSHIFT, Now: t0.Add(25 * time.Millisecond)}) {
		t.Fatal("expected lshift to complete modifier-only combo")
	}
	if len(sink.actions) != 1 || !sink.actions[0].isCombo {
		t.Fatalf("expected alt+space combo, got %+v", sink.actions)
	}
}

func TestCopilotHoldRightCtrl(t *testing.T) {
	rules, err := ParseMappings(map[string]string{
		"copilot": "rctrl",
		"apps":    "lalt+space",
	})
	if err != nil {
		t.Fatal(err)
	}
	sink := &mockSink{}
	eng := NewEngine(rules, DefaultSettings(), sink)
	t0 := time.Now()

	// Press Copilot (LWin + LShift + F23 within 50ms) -> should hold rctrl down.
	eng.HandleEvent(KeyEvent{VK: VK_LWIN, Now: t0})
	eng.HandleEvent(KeyEvent{VK: VK_LSHIFT, Now: t0.Add(5 * time.Millisecond)})
	eng.HandleEvent(KeyEvent{VK: VK_F23, Now: t0.Add(10 * time.Millisecond)})

	if len(sink.actions) != 1 || sink.actions[0].vk != VK_RCONTROL || sink.actions[0].up {
		t.Fatalf("expected rctrl keydown, got %+v", sink.actions)
	}

	// While holding Copilot, pressing 'C' should pass through normally (0ms delay).
	if eng.HandleEvent(KeyEvent{VK: 'C', Now: t0.Add(100 * time.Millisecond)}) {
		t.Fatal("expected 'C' to pass through while Copilot/rctrl is held")
	}
	if eng.HandleEvent(KeyEvent{VK: 'C', IsUp: true, Now: t0.Add(130 * time.Millisecond)}) {
		t.Fatal("expected 'C' keyup to pass through")
	}

	// Releasing F23, LShift, LWin discards their real key-ups and releases rctrl on the last one.
	if !eng.HandleEvent(KeyEvent{VK: VK_F23, IsUp: true, Now: t0.Add(200 * time.Millisecond)}) {
		t.Fatal("expected F23 up discarded")
	}
	if len(sink.actions) != 1 {
		t.Fatalf("expected rctrl to stay held until all copilot keys are released, got %+v", sink.actions)
	}
	if !eng.HandleEvent(KeyEvent{VK: VK_LSHIFT, IsUp: true, Now: t0.Add(202 * time.Millisecond)}) {
		t.Fatal("expected LShift up discarded")
	}
	if !eng.HandleEvent(KeyEvent{VK: VK_LWIN, IsUp: true, Now: t0.Add(204 * time.Millisecond)}) {
		t.Fatal("expected LWin up discarded")
	}

	if len(sink.actions) != 2 || sink.actions[1].vk != VK_RCONTROL || !sink.actions[1].up {
		t.Fatalf("expected rctrl keyup on release, got %+v", sink.actions)
	}
}

func TestFirstRunGeneratesSettingsAndMappings(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	mappingsPath := filepath.Join(dir, "mappings.json")

	settings, err := LoadOrCreateSettings(settingsPath)
	if err != nil {
		t.Fatalf("LoadOrCreateSettings failed: %v", err)
	}
	if settings.ComboTimeoutMs != 100 || settings.CopilotTimeoutMs != 50 {
		t.Fatalf("unexpected default settings: %+v", settings)
	}
	if _, err := os.Stat(settingsPath); err != nil {
		t.Fatalf("expected settings.json to be created: %v", err)
	}

	rules, err := LoadOrCreateMappings(mappingsPath)
	if err != nil {
		t.Fatalf("LoadOrCreateMappings failed: %v", err)
	}
	if len(rules) != 2 {
		t.Fatalf("expected 2 default rules, got %d", len(rules))
	}
	if _, err := os.Stat(mappingsPath); err != nil {
		t.Fatalf("expected mappings.json to be created: %v", err)
	}
}

package main

import (
	"time"
)

// keyBindrMagic is placed in KEYBDINPUT.dwExtraInfo so our WH_KEYBOARD_LL hook
// recognizes its own injected events and passes them through untouched.
const keyBindrMagic uintptr = 0x4B424E44 // "KBND"

// KeyEvent represents a normalized keyboard event from WH_KEYBOARD_LL.
type KeyEvent struct {
	VK        uint16
	ScanCode  uint16
	Extended  bool
	IsUp      bool
	ExtraInfo uintptr
	Now       time.Time
}

// OutputSink abstracts SendInput and timer control so the engine can be unit-tested.
type OutputSink interface {
	SendKey(vk uint16, scan uint16, extended bool, up bool)
	SendCombo(specs []KeySpec)
	ArmTimer(ms uint32)
	CancelTimer()
}

type bufferedKey struct {
	vk       uint16
	scan     uint16
	extended bool
}

// Engine implements the low-level key remapping state machine.
type Engine struct {
	sink             OutputSink
	comboTimeoutMs   int
	copilotTimeoutMs int

	copilotRule    *MappingRule
	immediateRules map[uint16]MappingRule
	comboRules     []MappingRule

	// Physical keys currently down in the OS (already sent to OS).
	physDown  map[uint16]bool
	physOrder []uint16

	// Keys whose real key-up must be discarded because we suppressed or
	// synthetically released them when a combo triggered.
	suppressedUp map[uint16]bool

	// General combo buffer (< comboTimeoutMs).
	buffered []bufferedKey

	// Copilot detection buffer (< copilotTimeoutMs).
	copilotActive   bool
	copilotStart    time.Time
	copilotKeys     []bufferedKey
	copilotHeld     bool
	copilotHeldKeys map[uint16]bool
	copilotTarget   []KeySpec
}

// NewEngine builds an Engine from parsed rules and settings.
func NewEngine(rules []MappingRule, settings Settings, sink OutputSink) *Engine {
	e := &Engine{
		sink:             sink,
		comboTimeoutMs:   settings.ComboTimeoutMs,
		copilotTimeoutMs: settings.CopilotTimeoutMs,
		immediateRules:   make(map[uint16]MappingRule),
		physDown:         make(map[uint16]bool),
		suppressedUp:     make(map[uint16]bool),
	}

	var singleExact []MappingRule
	for _, r := range rules {
		if r.IsCopilot {
			rc := r
			e.copilotRule = &rc
			continue
		}
		if len(r.Trigger) == 1 && r.Trigger[0].GenericMod == ModNone {
			singleExact = append(singleExact, r)
		} else {
			e.comboRules = append(e.comboRules, r)
		}
	}

	// A 1-key exact rule can be immediate (0ms delay) if it doesn't collide
	// with Copilot's LWin or act as a prefix of any multi-key comboRule.
	for _, r := range singleExact {
		vk := r.Trigger[0].VK
		if e.copilotRule != nil && vk == VK_LWIN {
			e.comboRules = append(e.comboRules, r)
			continue
		}
		if e.isPrefixOfAnyCombo(vk) {
			e.comboRules = append(e.comboRules, r)
			continue
		}
		e.immediateRules[vk] = r
	}

	return e
}

func (e *Engine) isPrefixOfAnyCombo(vk uint16) bool {
	for _, r := range e.comboRules {
		for _, spec := range r.Trigger {
			if spec.MatchesVK(vk) {
				return true
			}
		}
	}
	return false
}

// HandleEvent processes a single keyboard event.
// Returning true discards (swallows) the event; false passes it to CallNextHookEx.
func (e *Engine) HandleEvent(ev KeyEvent) bool {
	if ev.ExtraInfo == keyBindrMagic {
		return false
	}

	// 1. Key-up handling
	if ev.IsUp {
		if e.copilotActive {
			// User lifted LWin or LShift before F23 arrived -> flush copilot buffer normally.
			e.flushCopilotBuffer()
		}
		if e.copilotHeld && e.copilotHeldKeys[ev.VK] {
			delete(e.copilotHeldKeys, ev.VK)
			delete(e.suppressedUp, ev.VK)
			if len(e.copilotHeldKeys) == 0 {
				e.copilotHeld = false
				for i := len(e.copilotTarget) - 1; i >= 0; i-- {
					sp := e.copilotTarget[i]
					e.sink.SendKey(sp.VK, 0, sp.Extended, true)
				}
				e.copilotTarget = nil
			}
			return true
		}
		if e.suppressedUp[ev.VK] {
			delete(e.suppressedUp, ev.VK)
			return true
		}
		if len(e.buffered) > 0 {
			// If releasing a buffered key (or any key while buffered), check if
			// buffered+physDown was an exact match waiting on a longer prefix.
			if rule, ok := e.findExactMatch(e.activeKeysList()); ok {
				e.triggerComboRule(rule, 0, 0, false, false)
			} else {
				e.flushComboBuffer()
			}
		}
		e.removePhysDown(ev.VK)
		return false
	}

	// 2. Key-down handling: discard auto-repeat of suppressed or already-buffered keys.
	if e.suppressedUp[ev.VK] {
		return true
	}
	if e.isBuffered(ev.VK) || e.isCopilotBuffered(ev.VK) {
		return true
	}
	if e.physDown[ev.VK] {
		// Auto-repeat of a key already held in OS: pass through normally.
		return false
	}

	// 3. Copilot mode (< copilotTimeoutMs for LWin + LShift + F23)
	if e.copilotRule != nil {
		if e.copilotActive {
			elapsed := ev.Now.Sub(e.copilotStart)
			if elapsed > time.Duration(e.copilotTimeoutMs)*time.Millisecond {
				e.flushCopilotBuffer()
			} else if ev.VK == VK_LSHIFT && len(e.copilotKeys) == 1 {
				e.copilotKeys = append(e.copilotKeys, bufferedKey{ev.VK, ev.ScanCode, ev.Extended})
				return true
			} else if ev.VK == VK_F23 && len(e.copilotKeys) == 2 {
				// All 3 Copilot keys pressed within < 50ms!
				e.sink.CancelTimer()
				e.copilotActive = false
				e.copilotHeldKeys = make(map[uint16]bool, 3)
				for _, k := range e.copilotKeys {
					e.suppressedUp[k.vk] = true
					e.copilotHeldKeys[k.vk] = true
				}
				e.copilotKeys = nil
				e.suppressedUp[ev.VK] = true
				e.copilotHeldKeys[ev.VK] = true

				if len(e.copilotRule.Target) == 1 {
					// Single-key target (e.g. rctrl): hold down until Copilot is released.
					e.copilotHeld = true
					e.copilotTarget = e.copilotRule.Target
					sp := e.copilotRule.Target[0]
					e.sink.SendKey(sp.VK, 0, sp.Extended, false)
				} else {
					e.copilotHeldKeys = nil
					e.sink.SendCombo(e.copilotRule.Target)
				}
				return true
			} else {
				e.flushCopilotBuffer()
			}
		} else if ev.VK == VK_LWIN && len(e.physDown) == 0 && len(e.buffered) == 0 {
			e.copilotActive = true
			e.copilotStart = ev.Now
			e.copilotKeys = []bufferedKey{{ev.VK, ev.ScanCode, ev.Extended}}
			e.sink.ArmTimer(uint32(e.copilotTimeoutMs))
			return true
		}
	}

	// 4. Immediate 1-key rules (0ms delay, e.g. apps -> alt+space)
	if len(e.physDown) == 0 && len(e.buffered) == 0 {
		if rule, ok := e.immediateRules[ev.VK]; ok {
			e.suppressedUp[ev.VK] = true
			e.sink.SendCombo(rule.Target)
			return true
		}
	}

	// 5. Fast-path bypass when no general multi-key combos are configured.
	// ("if only apps key and copilot key are in use use less than 50 delay check only")
	if len(e.comboRules) == 0 {
		e.addPhysDown(ev.VK)
		return false
	}

	// 6. General multi-key combo mode (< comboTimeoutMs buffering + retroactive release)
	candidate := append(e.activeKeysList(), ev.VK)

	exactRule, hasExact := e.findExactMatch(candidate)
	hasLonger := e.hasLongerPrefixMatch(candidate)

	if hasExact && !hasLonger {
		e.triggerComboRule(exactRule, ev.VK, ev.ScanCode, ev.Extended, true)
		return true
	}

	if hasExact || e.hasAnyPrefixMatch(candidate) {
		e.buffered = append(e.buffered, bufferedKey{ev.VK, ev.ScanCode, ev.Extended})
		e.sink.ArmTimer(uint32(e.comboTimeoutMs))
		return true
	}

	// Not a prefix of any combo: if buffered keys formed an exact match (waiting on
	// a longer prefix that didn't happen), trigger that exact match first?
	// Only if the new key isn't extending it; flush buffered keys normally so
	// normal typing/shortcuts like Ctrl+C work immediately.
	if len(e.buffered) > 0 {
		e.flushComboBuffer()
	}
	e.addPhysDown(ev.VK)
	return false
}

// OnTimer is called when the active timer (copilot or combo) expires.
func (e *Engine) OnTimer() {
	if e.copilotActive {
		e.flushCopilotBuffer()
		return
	}
	if len(e.buffered) > 0 {
		if rule, ok := e.findExactMatch(e.activeKeysList()); ok {
			e.triggerComboRule(rule, 0, 0, false, false)
			return
		}
		e.flushComboBuffer()
	}
}

func (e *Engine) triggerComboRule(rule MappingRule, curVK, curScan uint16, curExt bool, hasCur bool) {
	e.sink.CancelTimer()

	// 1. For keys already played to the OS (physDown), send synthetic key-ups
	//    in reverse order and mark their real key-ups to be discarded.
	for i := len(e.physOrder) - 1; i >= 0; i-- {
		vk := e.physOrder[i]
		if e.physDown[vk] {
			e.sink.SendKey(vk, 0, isExtendedVK(vk), true)
			delete(e.physDown, vk)
			e.suppressedUp[vk] = true
		}
	}
	e.physOrder = nil

	// 2. Discard all buffered keys (never sent to OS) and suppress their real key-ups.
	for _, k := range e.buffered {
		e.suppressedUp[k.vk] = true
	}
	e.buffered = nil

	// 3. Discard the completing key itself and suppress its real key-up.
	if hasCur {
		e.suppressedUp[curVK] = true
	}

	// 4. Fire the target combo.
	e.sink.SendCombo(rule.Target)
}

func (e *Engine) flushCopilotBuffer() {
	e.sink.CancelTimer()
	keys := e.copilotKeys
	e.copilotKeys = nil
	e.copilotActive = false
	for _, k := range keys {
		e.sink.SendKey(k.vk, k.scan, k.extended, false)
		e.addPhysDown(k.vk)
	}
}

func (e *Engine) flushComboBuffer() {
	e.sink.CancelTimer()
	keys := e.buffered
	e.buffered = nil
	for _, k := range keys {
		e.sink.SendKey(k.vk, k.scan, k.extended, false)
		e.addPhysDown(k.vk)
	}
}

func (e *Engine) activeKeysList() []uint16 {
	out := make([]uint16, 0, len(e.physOrder)+len(e.buffered))
	out = append(out, e.physOrder...)
	for _, k := range e.buffered {
		out = append(out, k.vk)
	}
	return out
}

func (e *Engine) addPhysDown(vk uint16) {
	if !e.physDown[vk] {
		e.physDown[vk] = true
		e.physOrder = append(e.physOrder, vk)
	}
}

func (e *Engine) removePhysDown(vk uint16) {
	if !e.physDown[vk] {
		return
	}
	delete(e.physDown, vk)
	for i, k := range e.physOrder {
		if k == vk {
			e.physOrder = append(e.physOrder[:i], e.physOrder[i+1:]...)
			break
		}
	}
}

func (e *Engine) isBuffered(vk uint16) bool {
	for _, k := range e.buffered {
		if k.vk == vk {
			return true
		}
	}
	return false
}

func (e *Engine) isCopilotBuffered(vk uint16) bool {
	for _, k := range e.copilotKeys {
		if k.vk == vk {
			return true
		}
	}
	return false
}

// findExactMatch returns a rule whose Trigger is satisfied 1-to-1 by keys.
func (e *Engine) findExactMatch(keys []uint16) (MappingRule, bool) {
	for _, r := range e.comboRules {
		if len(r.Trigger) != len(keys) {
			continue
		}
		if matchAllSpecs(r.Trigger, keys) {
			return r, true
		}
	}
	return MappingRule{}, false
}

// hasAnyPrefixMatch returns true if every key in keys matches a distinct spec
// in at least one comboRule's Trigger (so keys is a subset of that Trigger).
func (e *Engine) hasAnyPrefixMatch(keys []uint16) bool {
	for _, r := range e.comboRules {
		if len(keys) <= len(r.Trigger) && matchSubsetSpecs(keys, r.Trigger) {
			return true
		}
	}
	return false
}

// hasLongerPrefixMatch returns true if keys is a strict subset of at least one comboRule's Trigger.
func (e *Engine) hasLongerPrefixMatch(keys []uint16) bool {
	for _, r := range e.comboRules {
		if len(keys) < len(r.Trigger) && matchSubsetSpecs(keys, r.Trigger) {
			return true
		}
	}
	return false
}

// matchAllSpecs checks a 1-to-1 matching between specs and pressed VKs (order-independent).
func matchAllSpecs(specs []KeySpec, keys []uint16) bool {
	if len(specs) != len(keys) {
		return false
	}
	used := make([]bool, len(specs))
	var bt func(idx int) bool
	bt = func(idx int) bool {
		if idx == len(keys) {
			return true
		}
		for s := range specs {
			if !used[s] && specs[s].MatchesVK(keys[idx]) {
				used[s] = true
				if bt(idx + 1) {
					return true
				}
				used[s] = false
			}
		}
		return false
	}
	return bt(0)
}

// matchSubsetSpecs checks if every key in keys can be matched to a distinct spec in specs.
func matchSubsetSpecs(keys []uint16, specs []KeySpec) bool {
	if len(keys) > len(specs) {
		return false
	}
	used := make([]bool, len(specs))
	var bt func(idx int) bool
	bt = func(idx int) bool {
		if idx == len(keys) {
			return true
		}
		for s := range specs {
			if !used[s] && specs[s].MatchesVK(keys[idx]) {
				used[s] = true
				if bt(idx + 1) {
					return true
				}
				used[s] = false
			}
		}
		return false
	}
	return bt(0)
}

func isExtendedVK(vk uint16) bool {
	switch vk {
	case VK_RCONTROL, VK_RMENU, VK_LWIN, VK_RWIN, VK_APPS,
		VK_INSERT, VK_DELETE, VK_HOME, VK_END, VK_PRIOR, VK_NEXT,
		VK_LEFT, VK_UP, VK_RIGHT, VK_DOWN, VK_SNAPSHOT, VK_NUMLOCK:
		return true
	default:
		return false
	}
}

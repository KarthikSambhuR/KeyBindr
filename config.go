package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Settings holds application-level configuration from settings.json.
type Settings struct {
	StartOnStartup   bool `json:"start_on_startup"`
	ComboTimeoutMs   int  `json:"combo_timeout_ms"`
	CopilotTimeoutMs int  `json:"copilot_timeout_ms"`
}

// DefaultSettings returns the default application settings.
func DefaultSettings() Settings {
	return Settings{
		StartOnStartup:   false,
		ComboTimeoutMs:   100,
		CopilotTimeoutMs: 50,
	}
}

// MappingsFile represents the JSON structure of mappings.json.
// Users can define mappings either as a top-level map or under a "mappings" key.
type MappingsFile struct {
	Mappings map[string]string `json:"mappings"`
}

// KeySpec represents a single key requirement in a trigger or target combo.
// When GenericMod is non-zero, it matches either left or right variant of that modifier.
type KeySpec struct {
	VK         uint16
	GenericMod uint8 // 0 = exact VK, 1 = Ctrl, 2 = Shift, 3 = Alt, 4 = Win
	Extended   bool
}

const (
	ModNone  uint8 = 0
	ModCtrl  uint8 = 1
	ModShift uint8 = 2
	ModAlt   uint8 = 3
	ModWin   uint8 = 4
)

// MappingRule is a parsed trigger -> target remapping rule.
type MappingRule struct {
	RawTrigger string
	RawTarget  string
	IsCopilot  bool
	Trigger    []KeySpec
	Target     []KeySpec
}

// LoadOrCreateSettings reads settings.json next to the executable (or CWD),
// creating it with defaults if it does not exist.
func LoadOrCreateSettings(path string) (Settings, error) {
	cfg := DefaultSettings()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			out, merr := json.MarshalIndent(cfg, "", "  ")
			if merr == nil {
				_ = os.WriteFile(path, append(out, '\n'), 0644)
			}
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse %s: %w", path, err)
	}
	if cfg.ComboTimeoutMs <= 0 {
		cfg.ComboTimeoutMs = 100
	}
	if cfg.CopilotTimeoutMs <= 0 {
		cfg.CopilotTimeoutMs = 50
	}
	return cfg, nil
}

// LoadOrCreateMappings reads mappings.json, creating a minimal template if missing.
func LoadOrCreateMappings(path string) ([]MappingRule, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			defaultMap := MappingsFile{
				Mappings: map[string]string{
					"apps":    "lalt+space",
					"copilot": "rctrl",
				},
			}
			out, merr := json.MarshalIndent(defaultMap, "", "  ")
			if merr == nil {
				_ = os.WriteFile(path, append(out, '\n'), 0644)
			}
			return ParseMappings(defaultMap.Mappings)
		}
		return nil, err
	}

	// Support both {"mappings": {"a": "b"}} and flat {"a": "b"}.
	var wrapped MappingsFile
	if err := json.Unmarshal(data, &wrapped); err == nil && wrapped.Mappings != nil {
		return ParseMappings(wrapped.Mappings)
	}

	var flat map[string]string
	if err := json.Unmarshal(data, &flat); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return ParseMappings(flat)
}

// ParseMappings converts raw string mappings into validated MappingRules.
func ParseMappings(raw map[string]string) ([]MappingRule, error) {
	rules := make([]MappingRule, 0, len(raw))
	for trig, targ := range raw {
		trigTrim := strings.TrimSpace(trig)
		targTrim := strings.TrimSpace(targ)
		if trigTrim == "" || targTrim == "" {
			continue
		}
		targetSpecs, err := ParseCombo(targTrim, true)
		if err != nil {
			return nil, fmt.Errorf("invalid target %q for %q: %w", targ, trig, err)
		}

		if strings.EqualFold(trigTrim, "copilot") {
			rules = append(rules, MappingRule{
				RawTrigger: trigTrim,
				RawTarget:  targTrim,
				IsCopilot:  true,
				Target:     targetSpecs,
			})
			continue
		}

		triggerSpecs, err := ParseCombo(trigTrim, false)
		if err != nil {
			return nil, fmt.Errorf("invalid trigger %q: %w", trig, err)
		}
		rules = append(rules, MappingRule{
			RawTrigger: trigTrim,
			RawTarget:  targTrim,
			IsCopilot:  false,
			Trigger:    triggerSpecs,
			Target:     targetSpecs,
		})
	}
	return rules, nil
}

// ParseCombo parses a '+'-separated key combination such as "ctrl+shift+z+y+4" or "apps".
// When forTarget is true, generic modifiers resolve to their left-side VK codes for SendInput.
func ParseCombo(combo string, forTarget bool) ([]KeySpec, error) {
	parts := strings.Split(combo, "+")
	specs := make([]KeySpec, 0, len(parts))
	for _, p := range parts {
		token := strings.ToLower(strings.TrimSpace(p))
		if token == "" {
			return nil, fmt.Errorf("empty key token in %q", combo)
		}
		spec, ok := lookupKey(token, forTarget)
		if !ok {
			return nil, fmt.Errorf("unknown key %q", token)
		}
		specs = append(specs, spec)
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("empty combo")
	}
	return specs, nil
}

// ResolveConfigPath returns the path in the executable's directory if it exists,
// falling back to the current working directory.
func ResolveConfigPath(filename string) string {
	if exe, err := os.Executable(); err == nil {
		exeDirPath := filepath.Join(filepath.Dir(exe), filename)
		if _, err := os.Stat(exeDirPath); err == nil {
			return exeDirPath
		}
	}
	if cwd, err := os.Getwd(); err == nil {
		cwdPath := filepath.Join(cwd, filename)
		if _, err := os.Stat(cwdPath); err == nil {
			return cwdPath
		}
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), filename)
	}
	return filename
}

func lookupKey(token string, forTarget bool) (KeySpec, bool) {
	// Generic modifiers
	switch token {
	case "ctrl", "control":
		if forTarget {
			return KeySpec{VK: VK_LCONTROL}, true
		}
		return KeySpec{VK: VK_LCONTROL, GenericMod: ModCtrl}, true
	case "shift":
		if forTarget {
			return KeySpec{VK: VK_LSHIFT}, true
		}
		return KeySpec{VK: VK_LSHIFT, GenericMod: ModShift}, true
	case "alt", "menu":
		if forTarget {
			return KeySpec{VK: VK_LMENU}, true
		}
		return KeySpec{VK: VK_LMENU, GenericMod: ModAlt}, true
	case "win", "windows", "super", "meta", "cmd":
		if forTarget {
			return KeySpec{VK: VK_LWIN, Extended: true}, true
		}
		return KeySpec{VK: VK_LWIN, GenericMod: ModWin, Extended: true}, true
	}

	// Side-specific modifiers
	switch token {
	case "lctrl", "lcontrol":
		return KeySpec{VK: VK_LCONTROL}, true
	case "rctrl", "rcontrol":
		return KeySpec{VK: VK_RCONTROL, Extended: true}, true
	case "lshift":
		return KeySpec{VK: VK_LSHIFT}, true
	case "rshift":
		return KeySpec{VK: VK_RSHIFT}, true
	case "lalt", "lmenu":
		return KeySpec{VK: VK_LMENU}, true
	case "ralt", "rmenu", "altgr":
		return KeySpec{VK: VK_RMENU, Extended: true}, true
	case "lwin", "lsuper":
		return KeySpec{VK: VK_LWIN, Extended: true}, true
	case "rwin", "rsuper":
		return KeySpec{VK: VK_RWIN, Extended: true}, true
	}

	// Single letter a-z
	if len(token) == 1 && token[0] >= 'a' && token[0] <= 'z' {
		return KeySpec{VK: uint16('A' + (token[0] - 'a'))}, true
	}
	// Single digit 0-9
	if len(token) == 1 && token[0] >= '0' && token[0] <= '9' {
		return KeySpec{VK: uint16(token[0])}, true
	}

	if spec, ok := namedKeys[token]; ok {
		return spec, true
	}
	return KeySpec{}, false
}

// MatchesVK returns true if a physical VK code from WH_KEYBOARD_LL satisfies this KeySpec.
func (k KeySpec) MatchesVK(vk uint16) bool {
	switch k.GenericMod {
	case ModCtrl:
		return vk == VK_LCONTROL || vk == VK_RCONTROL || vk == VK_CONTROL
	case ModShift:
		return vk == VK_LSHIFT || vk == VK_RSHIFT || vk == VK_SHIFT
	case ModAlt:
		return vk == VK_LMENU || vk == VK_RMENU || vk == VK_MENU
	case ModWin:
		return vk == VK_LWIN || vk == VK_RWIN
	default:
		return vk == k.VK
	}
}

// IsModifierVK returns true if the VK code is any Ctrl, Shift, Alt, or Win key.
func IsModifierVK(vk uint16) bool {
	switch vk {
	case VK_LCONTROL, VK_RCONTROL, VK_CONTROL,
		VK_LSHIFT, VK_RSHIFT, VK_SHIFT,
		VK_LMENU, VK_RMENU, VK_MENU,
		VK_LWIN, VK_RWIN:
		return true
	default:
		return false
	}
}

var namedKeys = map[string]KeySpec{
	"apps":        {VK: VK_APPS, Extended: true},
	"context":     {VK: VK_APPS, Extended: true},
	"contextmenu": {VK: VK_APPS, Extended: true},
	"space":       {VK: VK_SPACE},
	"enter":       {VK: VK_RETURN},
	"return":      {VK: VK_RETURN},
	"tab":         {VK: VK_TAB},
	"esc":         {VK: VK_ESCAPE},
	"escape":      {VK: VK_ESCAPE},
	"backspace":   {VK: VK_BACK},
	"bs":          {VK: VK_BACK},
	"capslock":    {VK: VK_CAPITAL},
	"caps":        {VK: VK_CAPITAL},
	"numlock":     {VK: VK_NUMLOCK, Extended: true},
	"scrolllock":  {VK: VK_SCROLL},
	"pause":       {VK: VK_PAUSE},
	"break":       {VK: VK_PAUSE},
	"printscreen": {VK: VK_SNAPSHOT, Extended: true},
	"prtsc":       {VK: VK_SNAPSHOT, Extended: true},
	"insert":      {VK: VK_INSERT, Extended: true},
	"ins":         {VK: VK_INSERT, Extended: true},
	"delete":      {VK: VK_DELETE, Extended: true},
	"del":         {VK: VK_DELETE, Extended: true},
	"home":        {VK: VK_HOME, Extended: true},
	"end":         {VK: VK_END, Extended: true},
	"pgup":        {VK: VK_PRIOR, Extended: true},
	"pageup":      {VK: VK_PRIOR, Extended: true},
	"pgdn":        {VK: VK_NEXT, Extended: true},
	"pagedown":    {VK: VK_NEXT, Extended: true},
	"left":        {VK: VK_LEFT, Extended: true},
	"up":          {VK: VK_UP, Extended: true},
	"right":       {VK: VK_RIGHT, Extended: true},
	"down":        {VK: VK_DOWN, Extended: true},

	// Function keys
	"f1":  {VK: 0x70},
	"f2":  {VK: 0x71},
	"f3":  {VK: 0x72},
	"f4":  {VK: 0x73},
	"f5":  {VK: 0x74},
	"f6":  {VK: 0x75},
	"f7":  {VK: 0x76},
	"f8":  {VK: 0x77},
	"f9":  {VK: 0x78},
	"f10": {VK: 0x79},
	"f11": {VK: 0x7A},
	"f12": {VK: 0x7B},
	"f13": {VK: 0x7C},
	"f14": {VK: 0x7D},
	"f15": {VK: 0x7E},
	"f16": {VK: 0x7F},
	"f17": {VK: 0x80},
	"f18": {VK: 0x81},
	"f19": {VK: 0x82},
	"f20": {VK: 0x83},
	"f21": {VK: 0x84},
	"f22": {VK: 0x85},
	"f23": {VK: 0x86},
	"f24": {VK: 0x87},

	// Numpad
	"num0":     {VK: 0x60},
	"num1":     {VK: 0x61},
	"num2":     {VK: 0x62},
	"num3":     {VK: 0x63},
	"num4":     {VK: 0x64},
	"num5":     {VK: 0x65},
	"num6":     {VK: 0x66},
	"num7":     {VK: 0x67},
	"num8":     {VK: 0x68},
	"num9":     {VK: 0x69},
	"nummul":   {VK: 0x6A},
	"numadd":   {VK: 0x6B},
	"numsub":   {VK: 0x6D},
	"numdec":   {VK: 0x6E},
	"numdiv":   {VK: 0x6F, Extended: true},

	// OEM / punctuation
	"semicolon": {VK: 0xBA},
	";":         {VK: 0xBA},
	"equal":     {VK: 0xBB},
	"=":         {VK: 0xBB},
	"comma":     {VK: 0xBC},
	",":         {VK: 0xBC},
	"minus":     {VK: 0xBD},
	"-":         {VK: 0xBD},
	"period":    {VK: 0xBE},
	".":         {VK: 0xBE},
	"slash":     {VK: 0xBF},
	"/":         {VK: 0xBF},
	"grave":     {VK: 0xC0},
	"`":         {VK: 0xC0},
	"lbracket":  {VK: 0xDB},
	"[":         {VK: 0xDB},
	"backslash": {VK: 0xDC},
	"\\":        {VK: 0xDC},
	"rbracket":  {VK: 0xDD},
	"]":         {VK: 0xDD},
	"quote":     {VK: 0xDE},
	"'":         {VK: 0xDE},

	// Media keys
	"volumemute": {VK: 0xAD, Extended: true},
	"volumedown": {VK: 0xAE, Extended: true},
	"volumeup":   {VK: 0xAF, Extended: true},
	"medianext":  {VK: 0xB0, Extended: true},
	"mediaprev":  {VK: 0xB1, Extended: true},
	"mediastop":  {VK: 0xB2, Extended: true},
	"mediaplay":  {VK: 0xB3, Extended: true},
}

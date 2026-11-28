package agent

// GitHub Copilot in Visual Studio 2026 (18.10, 18.11) takes models of other
// vendors through Bring Your Own Model: Copilot Chat's model picker, Manage
// Models…, adds a custom endpoint provider, and Visual Studio keeps what it
// is given in one JSON array of providers, read again when Copilot Chat
// starts. The file is
// %LOCALAPPDATA%\Microsoft\VisualStudio\Copilot\BringYourOwnModel\
// ConfiguredBringYourOwnModel_v2.json (BringYourOwnKeyConfigFileReaderWriter),
// and a provider there is:
//
//	{"SchemaVersion": 5, "Name": "openai-compatible", "ReferenceId": …,
//	 "UserConfigurationId": "", "IsApiKeyAvailable": false,
//	 "Endpoint": 11, "IsEnabled": true, "CustomURL": <endpoint>,
//	 "Models": [{"Id": …, "DisplayName": …, "ProviderName": "openai-compatible",
//	   "IsCustom": true, "IsSelected": true, "CustomURL": …,
//	   "WireApi": "Completions", "IsToolCallingEnabled": true,
//	   "IsVisionEnabled": …, "MaxInputTokens": …, "MaxOutputTokens": …}]}
//
// Endpoint 11 is the build's own OpenAI-compatible ("Custom Endpoint")
// provider (OpenAICompatibleModelProvider), and its key is optional
// (ByokProviderEndpoints.GetApiKeyRequirement: Optional), so a provider
// with IsApiKeyAvailable false sends no Authorization header at all. That
// suits magpie: its gateway listens on loopback only and takes a request
// there without a key, so no proxy stands between Visual Studio and it.
// The file itself keeps no key to write; a model's CustomURL is the base
// the chat appends /chat/completions to (and /models, when Manage Models
// lists a provider's models: a real 18.12 wrote http://127.0.0.1:8944/v1
// and its proxy logged POST /v1/chat/completions), so magpie writes the
// gateway's /v1, not the completions URL VS Code's file takes. Every
// magpie model is listed there with tool calling on (Copilot's agent mode
// lists only models that call tools). The gateway knows the requests by
// their User-Agent, as it does for any agent whose key it isn't given.
//
// The user's other providers stay as they are. One named openai-compatible
// that was there before magpie is stashed whole and put back on Disconnect,
// the way an agent's own provider is. A model the user unticked in Manage
// Models (IsSelected false) stays unticked through a sync.
//
// Visual Studio 18.11's picker lists a custom endpoint model disabled
// until Copilot's Bring Your Own Key gate is unlocked (ByokModelLoader's
// CreateByokModel takes SupportsBringYourOwnKey for the model's State).
// Unlocking it is a change to Microsoft.VisualStudio.Copilot.UI.Core.dll,
// not to a config file, and is not something magpie writes: the separate
// open-source vs-copilot-byok patcher does it, and clears the assembly's
// NGen image, which would otherwise keep serving the old code. The notice
// says so. Checked against Visual Studio 18.11's assemblies and a real
// ConfiguredBringYourOwnModel_v2.json written by its own Manage Models
// dialog.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/edit"
)

// copilotVSID is the agent's id. Its requests carry no key naming it: the
// gateway reads its User-Agent.
const copilotVSID = "copilot-visualstudio"

// copilotVSProvider is the name Visual Studio requires of a custom endpoint
// provider (ByokSupportedProviderNames.OpenAiCompatible).
const copilotVSProvider = "openai-compatible"

// copilotVSEndpoint is CopilotModelEndpoint 11, the OpenAI-compatible custom
// endpoint.
const copilotVSEndpoint = 11

// copilotVSRef is magpie's ReferenceId in the provider, a stable 32 hex
// characters as Visual Studio's own ids are (md5 of "magpie-copilot-visualstudio").
// Visual Studio doesn't use it for a provider without a key; it tells
// magpie's provider from one the user added by hand while the URL matches.
const copilotVSRef = "865803da4f6b1bdb1863b3ace7035a08"

// copilotVSWhere finds magpie's provider: a custom endpoint is one per
// Visual Studio, and VS merges the ones with the same endpoint anyway.
var copilotVSWhere = map[string]string{"Name": copilotVSProvider}

// copilotVSDLL is the assembly whose folder says a Visual Studio has Copilot.
const copilotVSDLL = "Microsoft.VisualStudio.Copilot.UI.Core.dll"

func copilotVisualStudio(home string) *Agent {
	return copilotVisualStudioAt(copilotVSPath(home), copilotVSInstalled)
}

// copilotVSPath is ConfiguredBringYourOwnModel_v2.json where Visual Studio
// keeps it (Environment.SpecialFolder.LocalApplicationData).
func copilotVSPath(home string) string {
	base := appdir.Getenv("LOCALAPPDATA")
	if base == "" {
		base = filepath.Join(home, "AppData", "Local")
	}
	return filepath.Join(base, "Microsoft", "VisualStudio", "Copilot", "BringYourOwnModel", "ConfiguredBringYourOwnModel_v2.json")
}

// copilotVSInstalled reports whether a Visual Studio on this machine has
// Copilot: the extension's folder under an install, which may be on any
// drive (a user's F:\Microsoft Visual Studio\18\Community), found by the
// folder's name alone. MAGPIE_VISUALSTUDIO_DIR names one folder to look in,
// the extension's or the install's.
func copilotVSInstalled() bool {
	copilotVSFound.once.Do(func() { copilotVSFound.ok = copilotVSScan() })
	return copilotVSFound.ok
}

// copilotVSFound is the answer of the scan above, asked once for the
// process: every All() built it again, and a drive's folders are not cheap
// to walk on every window poll. A Visual Studio installed while magpie
// runs shows at its next start.
var copilotVSFound struct {
	once sync.Once
	ok   bool
}

func copilotVSScan() bool {
	if runtime.GOOS != "windows" {
		return false
	}
	if d := appdir.Getenv("MAGPIE_VISUALSTUDIO_DIR"); d != "" {
		for _, p := range []string{
			filepath.Join(d, copilotVSDLL),
			filepath.Join(d, "Common7", "IDE", "Extensions", "Microsoft", "Copilot", copilotVSDLL),
		} {
			if _, err := os.Stat(p); err == nil {
				return true
			}
		}
		return false
	}
	var programs []string
	for _, k := range []string{"ProgramFiles", "ProgramW6432", "ProgramFiles(x86)"} {
		if d := appdir.Getenv(k); d != "" {
			programs = append(programs, d)
		}
	}
	// an install the user put on another drive: Visual Studio's own folder
	// at a drive's root, as a second install is often placed
	var roots []string
	for _, d := range programs {
		roots = append(roots, d)
	}
	for _, letter := range []string{"C", "D", "E", "F", "G", "H"} {
		roots = append(roots, letter+":\\")
	}
	for _, root := range roots {
		ms, _ := filepath.Glob(filepath.Join(root, "Microsoft Visual Studio", "*", "*", "Common7", "IDE", "Extensions", "Microsoft", "Copilot", copilotVSDLL))
		if len(ms) > 0 {
			return true
		}
	}
	return false
}

func copilotVisualStudioAt(path string, installed func() bool) *Agent {
	wired := func() bool {
		raw, ok := edit.GetJSONItem(path, copilotVSWhere)
		return ok && copilotVSOurs(raw, copilotVSReach(path))
	}
	return atomic(&Agent{
		ID: copilotVSID, Name: "Copilot (Visual Studio)", Icon: "githubcopilot",
		Aliases: []string{"visualstudio", "visual-studio", "vs", "vs2026", "devenv"},
		Dir:     filepath.Dir(path), Path: path,
		detect: func() bool { return installed() || wired() },
		Notice: func() string {
			if !wired() {
				return ""
			}
			return noticeCopilotvisualstudio.String()
		},
		Sync: func() error {
			if !wired() {
				return nil
			}
			return copilotVSWrite(path)
		},
		Check: func() string {
			if !wired() {
				return ""
			}
			raw, _ := edit.GetJSONItem(path, copilotVSWhere)
			url := copilotVSReach(path)
			ours := map[string]bool{}
			for _, m := range sharedModels(copilotVSID) {
				ours[m.ID] = true
			}
			for _, m := range gjson.Parse(raw).Get("Models").Array() {
				if !ours[m.Get("Id").String()] {
					continue
				}
				if u := m.Get("CustomURL").String(); u != url {
					return whatsOff("Copilot (Visual Studio)", path, "CustomURL", u, url)
				}
			}
			return ""
		},
		// its picker lists the models picked for it (#1508)
		ListsModels: true,
		Fields: []Field{{
			Key: "provider", Label: "provider",
			Get: func() string {
				if wired() {
					return magpieID
				}
				return ""
			},
			Set: func(v string) error {
				if v == "" {
					return copilotVSClear(path)
				}
				return copilotVSWrite(path)
			},
			Options: func(map[string]string) []Option {
				return []Option{{Value: magpieID, Label: "magpie", Icon: "magpie", Note: "every magpie model in Copilot Chat's model picker"}}
			},
		}},
	}, path)
}

// copilotVSBase is what a provider's CustomURL holds: the gateway's /v1,
// the base Visual Studio appends /chat/completions and /models to.
func copilotVSBase() string { return gatewayV1() }

// copilotVSReach is where magpie's provider sends: the gateway, or the
// address a proxy in front of it gives the gateway's path. Visual Studio's
// CustomURL is the gateway's /v1, so a company's reverse proxy
// (https://ai.corp.example/magpie/v1, #1985) or a compliance proxy on this
// machine (http://127.0.0.1:8788/<route>/v1) keeps its own path in front of
// it, and a billion-context lane names the gateway at the end of its path.
// Either is magpie still: the chain needs no probe, another address is
// asked once, in the background, as every agent's is (zedReach).
func copilotVSReach(path string) string {
	raw, _ := edit.GetJSONItem(path, copilotVSWhere)
	u := gjson.Parse(raw).Get("CustomURL").String()
	if u == "" || u == copilotVSBase() {
		return copilotVSBase()
	}
	// a chain names the gateway at the end of its path: sure without asking
	if surelyMagpie(u, copilotVSBase()) {
		return u
	}
	if base, ok := proxyBase(u, copilotVSBase()); ok {
		magpieAsked(base)
		if surelyMagpie(u, copilotVSBase()) {
			return u
		}
	}
	return copilotVSBase()
}

// copilotVSOurs says the provider raw is magpie's at url: its ReferenceId
// is, or its models point at url (Visual Studio's own save may keep the
// models and drop the id, which its validator rebuilds providers without).
func copilotVSOurs(raw, url string) bool {
	m := gjson.Parse(raw)
	if m.Get("ReferenceId").String() == copilotVSRef {
		return true
	}
	for _, model := range m.Get("Models").Array() {
		if model.Get("CustomURL").String() == url {
			return true
		}
	}
	return false
}

// copilotVSWrite writes magpie's provider into the file, made private as
// Visual Studio makes the folder, and creates the file when there is none.
// A provider of the user's named openai-compatible is stashed whole before
// magpie replaces it.
func copilotVSWrite(path string) error {
	cur, exists := edit.GetJSONItem(path, copilotVSWhere)
	if exists && !copilotVSOurs(cur, copilotVSReach(path)) {
		key := copilotVSID + ".byok.was"
		if unstash(key) == "" {
			stash(map[string]string{key: cur})
		}
	}
	if !exists {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte("[]\n"), 0o600); err != nil {
				return err
			}
			stash(map[string]string{copilotVSID + ".byok.made": "1"})
		}
	}
	return edit.SetJSONItem(path, copilotVSWhere, copilotVSProviderJSON(cur, copilotVSReach(path)))
}

// copilotVSClear takes magpie's provider out: the user's provider of the
// same name back as it was, or the provider alone when it was magpie's.
func copilotVSClear(path string) error {
	key := copilotVSID + ".byok.was"
	if was := unstash(key); was != "" {
		forget(key)
		return edit.SetJSONItem(path, copilotVSWhere, json.RawMessage(was))
	}
	if err := edit.DelJSONItem(path, copilotVSWhere); err != nil {
		return err
	}
	made := copilotVSID + ".byok.made"
	if unstash(made) != "1" {
		return nil
	}
	forget(made)
	raw, _ := edit.Read(path)
	var providers []json.RawMessage
	if json.Unmarshal(raw, &providers) != nil || len(providers) > 0 {
		return nil
	}
	return edit.Remove(path)
}

// copilotVSProviderJSON is magpie's provider as Visual Studio reads one:
// the catalog at the gateway's Chat Completions URL, keyless, with the
// tool calling Copilot's agent mode asks for, and every model the user
// unticked left unticked. A model of the user's in that provider, one
// magpie doesn't list, stays as it is.
func copilotVSProviderJSON(cur, url string) map[string]any {
	hidden := map[string]bool{}
	catalog := map[string]bool{}
	for _, m := range sharedModels(copilotVSID) {
		catalog[m.ID] = true
	}
	var kept []any
	for _, m := range gjson.Parse(cur).Get("Models").Array() {
		id := m.Get("Id").String()
		if id == "" {
			continue
		}
		if !catalog[id] {
			kept = append(kept, json.RawMessage(m.Raw))
			continue
		}
		if sel := m.Get("IsSelected"); sel.Exists() && !sel.Bool() {
			hidden[id] = true
		}
	}
	models := make([]any, 0, len(catalog)+len(kept))
	for _, m := range sharedModels(copilotVSID) {
		context := m.Context
		if context == 0 {
			context = unknownWindow(128000) // Visual Studio's own default for a custom endpoint
		}
		// the output is reserved out of the window the prompt fills
		output := maxTokens(m)
		if output <= 0 {
			output = 16000
		}
		output = outputOr(m, min(output, context/4))
		name := m.Name
		if name == "" {
			name = m.ID
		}
		models = append(models, map[string]any{
			"Id": m.ID, "DisplayName": name,
			"IsToolCallingEnabled": true, "IsVisionEnabled": m.Images,
			"MaxInputTokens": context, "MaxOutputTokens": output,
			"ProviderName": copilotVSProvider, "IsCustom": true,
			"IsSelected": !hidden[m.ID],
			"CustomURL":  url, "WireApi": "Completions",
		})
	}
	models = append(models, kept...)
	return map[string]any{
		"SchemaVersion": 5, "Name": copilotVSProvider, "ReferenceId": copilotVSRef,
		"UserConfigurationId": "", "IsApiKeyAvailable": false,
		"Models": models, "Endpoint": copilotVSEndpoint, "IsEnabled": true,
		"CustomURL": url,
	}
}

// what copilotvisualstudio says after a change (notice.go)
var (
	noticeCopilotvisualstudio = newNotice("Restart Visual Studio to see magpie's models in Copilot Chat's model picker. Visual Studio 18.11 keeps custom endpoint models disabled in that picker until Copilot's Bring Your Own Key gate is unlocked, which the open-source vs-copilot-byok patcher does to Microsoft.VisualStudio.Copilot.UI.Core.dll.")
)

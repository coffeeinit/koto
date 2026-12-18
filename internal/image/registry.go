package image

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/config"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/state"
	"github.com/coffeeinit/koto/internal/util"
)

// RegistryEntry records a named OCI registry configured via koto registry add.
type RegistryEntry struct {
	Name string `json:"Name"`
	URL  string `json:"URL"`
}

func loadRegistries() map[string]RegistryEntry {
	out := map[string]RegistryEntry{}
	_ = util.ReadJSON(state.StatePath("registries.json"), &out)
	return out
}

func saveRegistries(m map[string]RegistryEntry) error {
	return util.WriteJSON(state.StatePath("registries.json"), m)
}

// RegistryGroup implements koto registry <ls|add|inspect|login|logout|rm|search>.
func RegistryGroup(rest []string) error {
	if len(rest) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageRegistry3905)
	}
	verb, args := rest[0], rest[1:]
	switch verb {
	case "ls", "list":
		jsonOut := false
		for _, a := range args {
			if a == "--json" || a == "-o" || a == "json" {
				jsonOut = true
			}
		}
		regs := loadRegistries()
		if jsonOut {
			type row struct {
				Name string `json:"name"`
				URL  string `json:"url"`
			}
			var rows []row
			for k, v := range regs {
				rows = append(rows, row{k, v.URL})
			}
			if len(rows) == 0 {
				cfg := config.LoadHostConfig()
				u := cfg.Registry
				if u == "" {
					u = DefaultLocalRegistry
				}
				rows = []row{{"default", u}}
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
			data, _ := json.MarshalIndent(rows, "", "  ")
			util.Outf("%s", data)
			return nil
		}
		if len(regs) > 0 {
			var names []string
			for k := range regs {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, k := range names {
				util.Outf("%s\t%s", k, regs[k].URL)
			}
			return nil
		}
		cfg := config.LoadHostConfig()
		if cfg.Registry != "" {
			util.Outf("default\t%s", cfg.Registry)
		} else {
			util.Outf("default\t%s (koto-registry, docs/REGISTRY.md)", DefaultLocalRegistry)
		}
		return nil
	case "add":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageRegistryAdd)
		}
		if err := util.ValidName("registry", args[0]); err != nil {
			return err
		}
		if !strings.Contains(args[1], ".") && !strings.Contains(args[1], ":") && !strings.Contains(args[1], "localhost") {
			return errs.Fail(errs.ExitUsage, "invalid registry URL %q (want host[:port] or https://host)", args[1])
		}
		regs := loadRegistries()
		if _, exists := regs[args[0]]; exists {
			return errs.Fail(errs.ExitFailed, "registry %q already exists; rm it first to replace", args[0])
		}
		regs[args[0]] = RegistryEntry{Name: args[0], URL: args[1]}
		if err := saveRegistries(regs); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		// Adding a named registry must NOT silently become the
		// default: that broke unqualified docker.io pulls/lookups
		// (alpine:3.20 resolved to a dead localhost registry).
		// Default is set only via KOTO_REGISTRY / explicit config.
		util.Outf("%s", args[0])
		return nil
	case "inspect":
		if len(args) == 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageRegistryInspect)
		}
		regs := loadRegistries()
		cfg := config.LoadHostConfig()
		var objs []any
		for _, name := range args {
			if e, ok := regs[name]; ok {
				objs = append(objs, e)
			} else if name == "default" && cfg.Registry != "" {
				objs = append(objs, RegistryEntry{Name: name, URL: cfg.Registry})
			} else {
				return errs.NotFound("registry", name)
			}
		}
		return cli.InspectObjects(objs, "")
	case "login":
		if len(args) == 0 {
			return errs.Fail(errs.ExitUsage, cli.UsageRegistryLoginB197)
		}
		return TokenLogin(args)
	case "logout", "rm":
		if len(args) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageRegistry, verb)
		}
		t := state.LoadTokens()
		regs := loadRegistries()
		tokKey := resolveRegistryTokenKey(args[0], regs)
		delete(t, args[0])
		delete(t, tokKey)
		if err := state.SaveTokens(t); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		if verb == "rm" {
			if entry, ok := regs[args[0]]; ok {
				// Clear a default left pointing at the removed
				// registry (older versions set it on add).
				cfg := config.LoadHostConfig()
				host := strings.TrimRight(strings.TrimPrefix(strings.TrimPrefix(entry.URL, "https://"), "http://"), "/")
				if cfg.Registry == host {
					cfg.Registry = ""
					_ = config.SaveHostConfig(cfg)
				}
			}
			delete(regs, args[0])
			_ = saveRegistries(regs)
		}
		util.Outf("%s", args[0])
		return nil
	case "search":
		jsonOut := false
		var term []string
		for _, a := range args {
			if a == "--json" {
				jsonOut = true
			} else {
				term = append(term, a)
			}
		}
		if len(term) != 1 {
			return errs.Fail(errs.ExitUsage, cli.UsageRegistrySearch)
		}
		return searchCatalog(term[0], jsonOut)
	default:
		return errs.Fail(errs.ExitUsage, "unknown registry command %q", verb)
	}
}

func resolveRegistryTokenKey(nameOrHost string, regs map[string]RegistryEntry) string {
	key := nameOrHost
	if entry, ok := regs[nameOrHost]; ok && entry.URL != "" {
		key = entry.URL
	}
	key = strings.TrimPrefix(strings.TrimPrefix(key, "https://"), "http://")
	return strings.TrimRight(key, "/")
}

func searchCatalog(term string, jsonOut bool) error {
	reg := config.DefaultRegistry()
	if reg == "" {
		reg = DefaultLocalRegistry
	}
	baseURL, _ := registryBaseURL(ImageRef{Registry: reg})
	hc := &http.Client{Timeout: 10 * time.Second}
	var matches []string
	url := strings.TrimRight(baseURL, "/") + "/v2/_catalog?n=100"
	for url != "" {
		next, found, err := catalogPage(hc, url, baseURL, credHostFor(reg), term)
		if err != nil {
			return err
		}
		matches = append(matches, found...)
		url = next
	}
	if jsonOut {
		if matches == nil {
			matches = []string{}
		}
		data, _ := json.MarshalIndent(matches, "", "  ")
		util.Outf("%s", data)
		return nil
	}
	for _, r := range matches {
		util.Outf("%s", r)
	}
	return nil
}

func credHostFor(reg string) string {
	return strings.TrimPrefix(strings.TrimPrefix(reg, "https://"), "http://")
}

func catalogPage(hc *http.Client, url, baseURL, credHost, term string) (string, []string, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", nil, errs.Fail(errs.ExitFailed, "%v", err)
	}
	if u, tok, ok := state.RegistryCreds(credHost); ok && credHost != "" {
		req.SetBasicAuth(u, tok)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", nil, errs.Fail(errs.ExitHost, "registry catalog %s: %v", baseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", nil, errs.Fail(errs.ExitFailed, "registry catalog HTTP %d", resp.StatusCode)
	}
	var cat struct {
		Repositories []string `json:"repositories"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&cat); err != nil {
		return "", nil, errs.Fail(errs.ExitFailed, "decode catalog: %v", err)
	}
	var found []string
	for _, r := range cat.Repositories {
		if strings.Contains(strings.ToLower(r), strings.ToLower(term)) {
			found = append(found, r)
		}
	}
	next := ""
	if link := resp.Header.Get("Link"); link != "" {
		// </v2/_catalog?n=100&last=x>; rel="next"
		if i := strings.Index(link, "<"); i >= 0 {
			if j := strings.Index(link[i:], ">"); j > 0 {
				next = strings.TrimRight(baseURL, "/") + link[i+1:i+j]
			}
		}
	}
	return next, found, nil
}

// TokenLogin reads a registry token from stdin and saves it.
// With no name, it lists the saved registries.
func TokenLogin(rest []string) error {
	var username string
	fs := cli.NewFlags()
	fs.Str("username,u", &username)
	args, err := fs.Parse(rest, cli.UsageRegistryLogin)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		return errs.Fail(errs.ExitUsage, cli.UsageRegistryLoginB197)
	}
	tokens := state.LoadTokens()
	switch args[0] {
	case "ls":
		var hosts []string
		for h := range tokens {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		for _, h := range hosts {
			util.Outf("%s\t%s", h, tokens[h].Username)
		}
		return nil
	case "rm":
		if len(args) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageTokenRm)
		}
		delete(tokens, args[1])
		if err := state.SaveTokens(tokens); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", args[1])
		return nil
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageRegistryLogin)
	}
	registryKey := resolveRegistryTokenKey(args[0], loadRegistries())
	fmt.Fprint(os.Stderr, "Token: ")
	r := bufio.NewReader(os.Stdin)
	line, err := r.ReadString('\n')
	if err != nil && line == "" {
		return errs.Fail(errs.ExitUsage, "no token on stdin (you can also set KOTO_TOKEN)")
	}
	tok := strings.TrimSpace(line)
	if tok == "" {
		return errs.Fail(errs.ExitUsage, "empty token")
	}
	if username == "" {
		username = "koto"
	}
	tokens[registryKey] = state.RegistryToken{Username: username, Token: tok}
	if err := state.SaveTokens(tokens); err != nil {
		return errs.Fail(errs.ExitFailed, "%v", err)
	}
	util.Outf("%s", registryKey)
	return nil
}

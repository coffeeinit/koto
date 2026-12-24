package image

// Image-level isolation policy: baked into the image at build time,
// stored in image.json (Config.Policy), mirrored to OCI labels
// org.koto.networking.* / org.koto.isolation.* so it survives
// push/pull/save/load, and covered by PolicyDigest so editing
// image.json to widen policy is detected on load/run.
// Immutable at runtime: change networking in firecracker.yml, rebuild.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/coffeeinit/koto/internal/network"
)

// ImagePolicy is the isolation policy baked into an image.
type ImagePolicy struct {
	Default        string   `json:"Default"`                  // deny|nat (deny = deny both ways except allows)
	NetworkingMode string   `json:"NetworkingMode,omitempty"` // deny|allowlist|allow-all (canonical firecracker.yml networking:)
	AllowOut       []string `json:"AllowOut,omitempty"`
	AllowIn        []string `json:"AllowIn,omitempty"`
	Jailer         bool     `json:"Jailer"`
	Seccomp        string   `json:"Seccomp,omitempty"`
	User           string   `json:"User,omitempty"`
	RootfsFormat   string   `json:"RootfsFormat,omitempty"`
	Exposed        []string `json:"Exposed,omitempty"`
	Profile        string   `json:"Profile,omitempty"` // e.g. ai-agent; travels with image
}

// PolicyFromYML builds the baked policy from firecracker.yml runtime fields.
// Default is deny unless networking mode is allow-all.
func PolicyFromYML(y *KotoYML) *ImagePolicy {
	p := &ImagePolicy{Default: "deny", Jailer: true, Seccomp: "advanced"}
	if y == nil {
		return p
	}
	dr := y.DefaultRun
	p.AllowOut = append([]string{}, dr.EgressAllow...)
	p.AllowIn = append([]string{}, dr.InboundAllow...)
	if dr.Egress == "nat" {
		p.Default = "nat"
	}
	p.NetworkingMode = dr.NetworkingMode
	if p.NetworkingMode == "" {
		p.NetworkingMode = network.ModeFor(dr.Egress, p.AllowOut, p.AllowIn)
	}
	if dr.Seccomp != "" {
		p.Seccomp = dr.Seccomp
	}
	if dr.Jailer != nil {
		p.Jailer = dr.Jailer.Enabled
	}
	if dr.User != "" {
		p.User = dr.User
	}
	if dr.Profile != "" {
		p.Profile = dr.Profile
	}
	return p
}

// PolicyForImage is the baked policy for one image in a (possibly
// multi-image) firecracker.yml: the file-level policy, overridden by the
// image's own networking:/profile: block when present. This is what
// makes per-agent images distinct: python-pypi and rust-crates can
// share a rootfs shape yet carry disjoint allowlists and therefore
// different PolicyDigests.
func PolicyForImage(y *KotoYML, yi YMLImage) *ImagePolicy {
	p := PolicyFromYML(y)
	if yi.HasFirewall || len(yi.AllowOut) > 0 || len(yi.AllowIn) > 0 || yi.Egress != "" {
		p.AllowOut = append([]string{}, yi.AllowOut...)
		p.AllowIn = append([]string{}, yi.AllowIn...)
		p.Default = "deny"
		if yi.Egress == "nat" {
			p.Default = "nat"
		}
		p.NetworkingMode = yi.NetworkingMode
		if p.NetworkingMode == "" {
			p.NetworkingMode = network.ModeFor(yi.Egress, p.AllowOut, p.AllowIn)
		}
	}
	if yi.Profile != "" {
		p.Profile = yi.Profile
	}
	if yi.Profile == "ai-agent" {
		p.Jailer = true
		if p.Seccomp == "" {
			p.Seccomp = "advanced"
		}
		if p.Default != "nat" && len(p.AllowOut) == 0 {
			p.AllowOut = nil // deny all outbound
		}
	}
	if yi.User != "" {
		p.User = yi.User
	}
	return p
}

// Summary is the build/inspect one-liner.
// Mode returns the canonical networking mode, deriving it for
// legacy records that predate the field.
func (p *ImagePolicy) Mode() string {
	if p == nil {
		return network.NetworkingDeny
	}
	if p.NetworkingMode != "" {
		return p.NetworkingMode
	}
	egress := ""
	if p.Default == "nat" {
		egress = "nat"
	}
	return network.ModeFor(egress, p.AllowOut, p.AllowIn)
}

func (p *ImagePolicy) Summary() string {
	if p == nil {
		return "networking: deny (in: deny, out: deny) [no baked policy: pulled/legacy image]"
	}
	return network.NetworkingSummary(p.Mode(), p.AllowOut, p.AllowIn) + " [baked into image]"
}

// IsolationSummary is the second build line.
func (p *ImagePolicy) IsolationSummary() string {
	if p == nil {
		return "isolation: jailer on, seccomp advanced, rootfs squashfs ro [defaults]"
	}
	jailer := "on"
	if !p.Jailer {
		jailer = "off (explicit in firecracker.yml)"
	}
	ro := "ro"
	if p.RootfsFormat == "ext4" {
		ro = "rw"
	}
	user := p.User
	if user == "" {
		user = "image default"
	}
	return fmt.Sprintf("isolation: jailer %s, seccomp %s, user %s, rootfs %s %s",
		jailer, p.Seccomp, user, p.RootfsFormat, ro)
}

func firstLabel(labels map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := labels[k]; v != "" {
			return v
		}
	}
	return ""
}

// mirrorPolicyLabels writes org.koto.* labels from the policy.
func mirrorPolicyLabels(img *Image) {
	p := img.Config.Policy
	if p == nil {
		return
	}
	if img.Config.Labels == nil {
		img.Config.Labels = map[string]string{}
	}
	l := img.Config.Labels
	l["org.koto.networking.mode"] = p.Mode()
	l["org.koto.networking.allow_out"] = strings.Join(p.AllowOut, ",")
	l["org.koto.networking.allow_in"] = strings.Join(p.AllowIn, ",")
	delete(l, "org.koto.firewall.default")
	delete(l, "org.koto.firewall.allow_out")
	delete(l, "org.koto.firewall.allow_in")
	l["org.koto.isolation.jailer"] = fmt.Sprint(p.Jailer)
	l["org.koto.isolation.seccomp"] = p.Seccomp
	if p.Profile != "" {
		l["org.koto.profile"] = p.Profile
	} else {
		delete(l, "org.koto.profile")
	}
}

// PolicyFromLabels reconstructs a policy from OCI labels (pull/load of
// an OCI-exported koto image). Nil when no koto policy labels exist:
// pulled foreign images then get deny-default at run time.
func PolicyFromLabels(labels map[string]string) *ImagePolicy {
	def, ok := labels["org.koto.firewall.default"]
	mode := labels["org.koto.networking.mode"]
	if (!ok || def == "") && mode == "" {
		return nil
	}
	if def == "" {
		def = "deny"
		if mode == network.NetworkingAllowAll {
			def = "nat"
		}
	}
	split := func(s string) []string {
		if strings.TrimSpace(s) == "" {
			return nil
		}
		return strings.Split(s, ",")
	}
	return &ImagePolicy{
		Default:        def,
		NetworkingMode: mode,
		AllowOut:       split(firstLabel(labels, "org.koto.networking.allow_out", "org.koto.firewall.allow_out")),
		AllowIn:        split(firstLabel(labels, "org.koto.networking.allow_in", "org.koto.firewall.allow_in")),
		Jailer:         labels["org.koto.isolation.jailer"] != "false",
		Seccomp:        labels["org.koto.isolation.seccomp"],
		Profile:        labels["org.koto.profile"],
	}
}

// ComputePolicyDigest hashes rootfs digest + canonical config/policy.
// Same rootfs + widened policy => different PolicyDigest. The rootfs
// Digest/ID stay as before (compatibility); PolicyDigest is the
// tamper-evidence field verified on load.
func ComputePolicyDigest(img *Image) string {
	cfg := img.Config
	if cfg.Policy != nil {
		p := *cfg.Policy
		p.AllowOut = append([]string{}, p.AllowOut...)
		p.AllowIn = append([]string{}, p.AllowIn...)
		p.Exposed = append([]string{}, p.Exposed...)
		sort.Strings(p.AllowOut)
		sort.Strings(p.AllowIn)
		sort.Strings(p.Exposed)
		cfg.Policy = &p
	}
	canonical, _ := json.Marshal(struct {
		Digest string
		Format string
		Config ImageConfig
	}{img.Digest, img.RootfsFormat, cfg})
	sum := sha256.Sum256(canonical)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// VerifyPolicyDigest errors when a stored PolicyDigest does not match
// the record contents (edited image.json). Legacy records without a
// PolicyDigest are accepted (deny-default applies at run).
func VerifyPolicyDigest(img *Image) error {
	if img.PolicyDigest == "" {
		return nil
	}
	if ComputePolicyDigest(img) != img.PolicyDigest {
		return fmt.Errorf("image %s policy digest mismatch: image.json was edited after build (baked firewall/isolation policy is tamper-evident); rebuild the image or restore image.json", img.Ref().String())
	}
	return nil
}

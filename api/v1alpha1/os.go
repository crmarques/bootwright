package v1alpha1

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

var imageDigest = regexp.MustCompile("^[0-9a-f]{64}$")

// MachineImageSpec selects either an artifact from the catalog or a remote image.
type MachineImageSpec struct {
	SHA256         string `json:"sha256,omitempty" explicit:"*"`
	Artifact       string `json:"artifact,omitempty" explicit:"*"`
	URL            string `json:"url,omitempty" explicit:"*"`
	TrustBundleRef string `json:"trustBundleRef,omitempty"`
}

// MachineInstallProfileSpec describes one RHEL installation.
type MachineInstallProfileSpec struct {
	OS               OSRelease         `json:"os"`
	Installer        *OSInstaller      `json:"installer,omitempty" arm:"true"`
	VSphereClone     *VSphereClone     `json:"vsphereClone,omitempty" arm:"true"`
	Subscription     *OSSubscription   `json:"subscription,omitempty"`
	Updates          *OSUpdates        `json:"updates,omitempty"`
	EgressProfileRef string            `json:"egressProfileRef,omitempty"`
	NTP              []ServerReference `json:"ntp,omitzero"`
	Partitioning     *OSPartitioning   `json:"partitioning,omitempty"`
	Customizations   *OSCustomizations `json:"customizations,omitempty"`
}

type OSRelease struct {
	Version string `json:"version"`
}

type OSInstaller struct {
	ImageRef       string          `json:"imageRef" explicit:"*"`
	ArtifactServer ServerReference `json:"artifactServer" explicit:"*"`
	PackageSource  string          `json:"packageSource,omitempty" enum:"image,subscription"`
}

type VSphereClone struct {
	Template              string `json:"template" explicit:"*"`
	RequireFIPS           *bool  `json:"requireFIPS,omitempty"`
	RequireDiskEncryption *bool  `json:"requireDiskEncryption,omitempty"`
}

type OSSubscription struct {
	EntitlementRef string `json:"entitlementRef,omitempty"`
}

type OSUpdates struct {
	Policy string `json:"policy,omitempty" enum:"none,release,latest"`
}

type OSPartitioning struct {
	Home string `json:"home,omitempty" enum:"automatic,none"`
}

type OSCustomizations struct {
	Localization *OSLocalization `json:"localization,omitempty"`
	Packages     *OSPackages     `json:"packages,omitempty"`
	Repositories *OSRepositories `json:"repositories,omitempty"`
	Services     *OSServices     `json:"services,omitempty"`
	Security     *OSSecurity     `json:"security,omitempty"`
}

type OSLocalization struct {
	Language          string   `json:"language,omitempty"`
	Formats           string   `json:"formats,omitempty"`
	Keyboard          string   `json:"keyboard,omitempty"`
	Timezone          string   `json:"timezone,omitempty"`
	AdditionalLocales []string `json:"additionalLocales,omitzero"`
}

type OSPackages struct {
	Install         []string `json:"install,omitzero"`
	ExcludeDocs     *bool    `json:"excludeDocs,omitempty"`
	InstallWeakDeps *bool    `json:"installWeakDeps,omitempty"`
}

type OSRepositories struct {
	Subscription *RepositorySubscription `json:"subscription,omitempty"`
	Configure    []OSRepository          `json:"configure,omitzero"`
}

type RepositorySubscription struct {
	Enable  []string `json:"enable,omitzero"`
	Disable []string `json:"disable,omitzero"`
}

// HTTPSURL is an absolute transport source without embedded credentials.
type HTTPSURL string

func (s HTTPSURL) valid() bool {
	u, err := url.Parse(string(s))
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(string(s), " \t\n\r")
}

type OSRepository struct {
	ID        string `json:"id"`
	BaseURL   string `json:"baseURL" explicit:"*"`
	GPGKeyURL string `json:"gpgKeyURL,omitempty" explicit:"*"`
}

type OSServices struct {
	Enabled  []string `json:"enabled,omitzero"`
	Disabled []string `json:"disabled,omitzero"`
}

type OSSecurity struct {
	SELinux        *SELinuxConfig    `json:"selinux,omitempty"`
	Firewall       *FirewallConfig   `json:"firewall,omitempty"`
	SSH            *SSHConfig        `json:"ssh,omitempty"`
	FIPS           *FIPSConfig       `json:"fips,omitempty"`
	DiskEncryption *OSDiskEncryption `json:"diskEncryption,omitempty"`
}

type SELinuxConfig struct {
	Mode string `json:"mode,omitempty" enum:"enforcing,permissive,disabled"`
}

type FirewallConfig struct {
	Enabled *bool `json:"enabled,omitempty"`
}

type SSHConfig struct {
	AllowedSources []string `json:"allowedSources,omitzero"`
}

type FIPSConfig struct {
	Enabled *bool `json:"enabled,omitempty"`
}

type OSDiskEncryption struct {
	Unlock                OSUnlock `json:"unlock"`
	RecoveryPassphraseRef string   `json:"recoveryPassphraseRef"`
}

type OSUnlock struct {
	TPM2 TPM2Binding `json:"tpm2"`
}

type TPM2Binding struct {
	PCRIDs []int `json:"pcrIds,omitzero"`
}

type EntitlementSpec struct {
	RHSM RHSMRegistration `json:"rhsm"`
}

type RHSMRegistration struct {
	OrganizationRef  string     `json:"organizationRef"`
	ActivationKeyRef string     `json:"activationKeyRef"`
	Satellite        *Satellite `json:"satellite,omitempty"`
}

type Satellite struct {
	Hostname       string `json:"hostname" explicit:"*"`
	TrustBundleRef string `json:"trustBundleRef"`
	ContentBaseURL string `json:"contentBaseURL,omitempty" explicit:"*"`
}

func (s Satellite) validate() error {
	if !validHost(s.Hostname) {
		return errors.New("hostname must name the Satellite or Capsule host")
	}
	if s.ContentBaseURL != "" {
		u, err := url.Parse(s.ContentBaseURL)
		if err != nil || u.Scheme != "https" || u.Hostname() != s.Hostname || u.User != nil || strings.ContainsAny(s.ContentBaseURL, "?#") {
			return errors.New("contentBaseURL requires HTTPS on the same Satellite or Capsule host without credentials, query or fragment")
		}
	}
	return nil
}

func (s MachineImageSpec) validate() error {
	if s.SHA256 != "" && !imageDigest.MatchString(s.SHA256) {
		return errors.New("spec.sha256 requires 64 lowercase hexadecimal digits")
	}
	if !exactlyOne(s.Artifact != "", s.URL != "") {
		return errors.New("spec requires one of artifact or url")
	}
	if s.URL == "" && s.TrustBundleRef != "" {
		return errors.New("spec.trustBundleRef requires spec.url")
	}
	if s.URL != "" {
		if !HTTPSURL(s.URL).valid() {
			return errors.New("spec.url must be an HTTPS source without user information")
		}
	}
	return nil
}

var osReleaseNumber = regexp.MustCompile(`^(0|[1-9][0-9]*)[.](0|[1-9][0-9]*)$`)

func (s *MachineInstallProfileSpec) requiresFIPS() bool {
	if v := s.VSphereClone; v != nil {
		return v.RequireFIPS != nil && *v.RequireFIPS
	}
	c := s.Customizations
	return c != nil && c.Security != nil && c.Security.FIPS != nil && c.Security.FIPS.Enabled != nil && *c.Security.FIPS.Enabled
}

func (s *MachineInstallProfileSpec) enablesFirewall() bool {
	c := s.Customizations
	return c != nil && c.Security != nil && c.Security.Firewall != nil && c.Security.Firewall.Enabled != nil && *c.Security.Firewall.Enabled
}

func (s *MachineInstallProfileSpec) requiresEncryption() bool {
	if v := s.VSphereClone; v != nil {
		return v.RequireDiskEncryption != nil && *v.RequireDiskEncryption
	}
	c := s.Customizations
	return c != nil && c.Security != nil && c.Security.DiskEncryption != nil
}

func (s MachineInstallProfileSpec) validate() error {
	if !osReleaseNumber.MatchString(s.OS.Version) {
		return errors.New("spec.os.version requires major.minor")
	}
	if !exactlyOne(s.Installer != nil, s.VSphereClone != nil) {
		return errors.New("spec requires either installer or vsphereClone")
	}
	if s.VSphereClone != nil && (!inventoryPath(s.VSphereClone.Template) || s.Partitioning != nil || s.Customizations != nil) {
		return errors.New("spec.vsphereClone requires an absolute template path and forbids partitioning or customizations")
	}
	c := s.Customizations
	if c != nil && c.Repositories != nil {
		for i, repo := range c.Repositories.Configure {
			for _, source := range []struct {
				name string
				url  HTTPSURL
			}{{"baseURL", HTTPSURL(repo.BaseURL)}, {"gpgKeyURL", HTTPSURL(repo.GPGKeyURL)}} {
				if source.name == "gpgKeyURL" && source.url == "" {
					continue
				}
				if !source.url.valid() {
					return fieldFailure{"os.invalid", fmt.Sprintf("spec.customizations.repositories.configure[%d].%s", i, source.name), "expected an absolute HTTPS URL without credentials"}
				}
			}
		}
	}
	usesSubscription := (s.Installer != nil && s.Installer.PackageSource == "subscription") || (c != nil && c.Repositories != nil && c.Repositories.Subscription != nil)
	if s.Subscription == nil || s.Subscription.EntitlementRef == "" {
		if usesSubscription {
			return errors.New("subscription content requires spec.subscription.entitlementRef")
		}
		if (s.Updates == nil || s.Updates.Policy != "none") && (c == nil || c.Repositories == nil || len(c.Repositories.Configure) == 0) {
			return errors.New("updates require an entitlement or a configured repository")
		}
	}
	if c == nil {
		return nil
	}
	if c.Services != nil && slices.Contains(c.Services.Disabled, "sshd") {
		return errors.New("spec.customizations.services cannot disable sshd")
	}
	sec := c.Security
	if sec == nil {
		return nil
	}
	firewall := sec.Firewall != nil && sec.Firewall.Enabled != nil && *sec.Firewall.Enabled
	if firewall && (c.Packages == nil || !slices.Contains(c.Packages.Install, "firewalld")) {
		return errors.New("spec.customizations.security.firewall needs the firewalld package")
	}
	if sec.SSH != nil && sec.SSH.AllowedSources != nil && !firewall {
		return errors.New("spec.customizations.security.ssh.allowedSources requires an enabled firewall")
	}
	if enc := sec.DiskEncryption; enc != nil {
		for _, pcr := range enc.Unlock.TPM2.PCRIDs {
			if pcr < 0 || pcr > 23 || pcr == 4 || pcr == 8 || pcr == 9 {
				return errors.New("spec.customizations.security.diskEncryption.unlock.tpm2.pcrIds includes a disallowed PCR")
			}
		}
	}
	return nil
}

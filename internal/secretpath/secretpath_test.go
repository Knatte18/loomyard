// secretpath_test.go covers which paths a Matcher refuses and the malformed-pattern refusal.

package secretpath_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/secretpath"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMatcher_Match(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		added       []string
		path        string
		wantPattern string
	}{
		{"NetrcFile", nil, ".netrc", ".netrc"},
		{"PypircFile", nil, "home/.pypirc", ".pypirc"},
		{"EnvAtRoot", nil, ".env", ".env"},
		{"EnvInSubdirectory", nil, "config/.env", ".env"},
		{"PemKey", nil, "certs/server.pem", "*.pem"},
		{"PrivateKey", nil, "home/id_rsa", "id_rsa"},
		{"CredentialsFile", nil, "credentials.json", "credentials*"},
		{"CredentialsWithNoExtension", nil, ".aws/credentials", "credentials*"},
		{"CredentialsToml", nil, "credentials.toml", "credentials*"},
		{"CredentialsCsvWithALongerName", nil, "credentials-prod.CSV", "credentials*"},
		{"CredentialsOldCopy", nil, "credentials.json.old", "credentials*"},
		{"CredentialsEditorBackup", nil, "credentials.json~", "credentials*"},
		{"CredentialsCSharpSourceAllowed", nil, "tests/CredentialsValidatorTests.cs", ""},
		{"CredentialsGoSourceAllowed", nil, "auth/credentials_test.go", ""},
		{"CredentialsTypeScriptSourceAllowed", nil, "src/credentials.test.ts", ""},
		{"CredentialsPythonSourceAllowed", nil, "app/credentials.py", ""},
		{"CredentialsRustSourceAllowed", nil, "src/credentials.rs", ""},
		{"SecretsJson", nil, "src/Secrets.json", "secrets.json"},
		{"SecretsYml", nil, "deploy/secrets.yml", "secrets.y*ml"},
		{"SecretsYaml", nil, "secrets.yaml", "secrets.y*ml"},
		{"EnvLocal", nil, "config/.env.local", ".env.*"},
		{"EnvProduction", nil, ".env.production", ".env.*"},
		{"EnvInCapitals", nil, "config/.ENV", ".env"},
		{"PemKeyInCapitals", nil, "certs/server.PEM", "*.pem"},
		{"CredentialsFileCapitalized", nil, "Credentials.json", "credentials*"},
		{"Ed25519Key", nil, "home/id_ed25519", "id_ed25519"},
		{"EcdsaKey", nil, "home/id_ecdsa", "id_ecdsa"},
		{"PfxKeyStore", nil, "certs/cert.pfx", "*.pfx"},
		{"P12KeyStore", nil, "certs/cert.p12", "*.p12"},
		{"PuttyKey", nil, "key.ppk", "*.ppk"},
		{"EnvExampleAllowed", nil, ".env.example", ""},
		{"EnvSampleAllowed", nil, "config/.env.sample", ""},
		{"EnvTemplateAllowed", nil, ".env.template", ""},
		{"AddedPatternRefusesEnvExample", []string{".env.ex*"}, ".env.example", ".env.ex*"},
		{"PublicKeyAllowed", nil, "id_rsa.pub", ""},
		{"OrdinaryFileAllowed", nil, "internal/foo/impl.go", ""},
		{"AddedBaseNamePattern", []string{"*.key"}, "tls/server.key", "*.key"},
		{"AddedSlashPatternMatchesWholePath", []string{"config/prod.json"}, "config/prod.json", "config/prod.json"},
		{"AddedSlashPatternSkipsDeeperPath", []string{"config/prod.json"}, "other/config/prod.json", ""},
		{"ShippedPatternWinsOverAdded", []string{".e*"}, ".env", ".env"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m, err := secretpath.New(tt.added)
			if err != nil {
				t.Fatalf("New(%q) error = %v", tt.added, err)
			}
			pattern, matched := m.Match(tt.path)
			if pattern != tt.wantPattern || matched != (tt.wantPattern != "") {
				t.Errorf("Match(%q) = (%q, %v); want (%q, %v)", tt.path, pattern, matched, tt.wantPattern, tt.wantPattern != "")
			}
			if uncommitted, _ := m.MatchUncommitted(tt.path); uncommitted != tt.wantPattern {
				t.Errorf("MatchUncommitted(%q) = %q; want %q, as for a committed file", tt.path, uncommitted, tt.wantPattern)
			}
		})
	}

	// A project commits these with its settings, so only an uncommitted one is taken to hold a secret.
	var shipped secretpath.Matcher
	for file, want := range map[string]string{
		".npmrc": ".npmrc", "web/.npmrc": ".npmrc", ".yarnrc.yml": ".yarnrc.yml", "src/NuGet.Config": "nuget.config",
		"src/appsettings.Development.json": "appsettings.*.json", "src/appsettings.json": "",
	} {
		if pattern, matched := shipped.Match(file); matched {
			t.Errorf("Match(%q) = %q; want none, since a project commits it", file, pattern)
		}
		if pattern, _ := shipped.MatchUncommitted(file); pattern != want {
			t.Errorf("MatchUncommitted(%q) = %q; want %q", file, pattern, want)
		}
	}
}

func TestNew_RefusesMalformedPattern(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	_, err := secretpath.New([]string{"*.key", "[unclosed"})
	if err == nil {
		t.Fatal("New() error = nil; want the malformed pattern refused")
	}
	if !strings.Contains(err.Error(), `"[unclosed"`) {
		t.Errorf("New() error = %q; want it to name the malformed pattern", err.Error())
	}
}

func TestHits_NamesEachPathAndPattern(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var m secretpath.Matcher
	hits := m.Hits([]string{"README.md", "keys/id_rsa", ".env"})
	want := []secretpath.Hit{{Path: "keys/id_rsa", Pattern: "id_rsa"}, {Path: ".env", Pattern: ".env"}}
	if !reflect.DeepEqual(hits, want) {
		t.Errorf("Hits() = %v; want %v", hits, want)
	}
}

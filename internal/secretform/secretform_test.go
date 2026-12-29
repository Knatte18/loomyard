// secretform_test.go covers which texts hold a secret, where it stands and that its fingerprint survives quoting.
// The samples are put together at run time, so this file holds no text of a secret's form.

package secretform_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/secretform"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFind_ReportsOnlyCertainForms(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		random   = "aB3dE5fG7hJ9kL1mN2pQ4rS6tU8vW0xY1zA2"
		hexText  = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		bodyLine = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7VJTUt9Us8cKj"
	)
	begin := "-----BEGIN " + "PRIVATE KEY-----"
	openSSH := "-----BEGIN " + "OPENSSH PRIVATE KEY-----"
	tests := []struct {
		name string
		text string
		// wantForm is empty for a text that holds no secret.
		wantForm string
		wantLine int
	}{
		{"GitHubToken", "a\nb\ntoken = ghp_" + random, "GitHub token", 2},
		{"GitHubFineGrainedToken", "github_" + "pat_" + random[:22] + "_" + random + random[:23], "GitHub token", 0},
		{"GitHubTokenAfterAnEscapedNewline", `{"text":"x\nghs_` + random + `"}`, "GitHub token", 0},
		{"SlackBotToken", "xoxb-" + "123456789012-1234567890123-" + random[:24], "Slack token", 0},
		{"GitHubStatelessToken", "ghs_" + "123456_" + random + "." + random + "." + random + ".", "GitHub token", 0},
		{"SlackRefreshToken", "xoxe-" + "1-" + random, "Slack token", 0},
		{"SlackRotatedAccessToken", "xoxe." + "xoxb-1-" + random, "Slack token", 0},
		{"SlackAppToken", "xapp-" + "1-A0123456789-1234567890123-" + hexText, "Slack token", 0},
		{"AnthropicKey", "x\nsk-ant-" + "api03-" + random + random + random, "Anthropic token", 1},
		{"PrivateKeyBlock", "x\n" + begin + "\n" + bodyLine + "\n" + bodyLine + "\n", "private key", 1},
		{"PrivateKeyInAJSONString", `{"key":"` + openSSH + `\n` + bodyLine + `\n"}`, "private key", 0},
		{"EncryptedPrivateKey", begin + "\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,0123\n\n" + bodyLine, "private key", 0},
		{"NPMRegistryToken", "registry=https://r.example\n//r.example/:_auth" + "Token=npm_" + random, "npm registry token", 1},
		{"NPMRegistryTokenOfAUUID", "//r.example/:_auth" + "Token = \"5d3f0c1e-7a2b-4c6d-8e9f-0a1b2c3d4e5f\"", "npm registry token", 0},
		{"NPMTokenWithNoRegistry", "a=b\n_auth" + "Token=npm_" + random, "npm registry token", 1},
		{"YarnRegistryToken", "npmAuth" + "Token: \"" + random + "\"", "npm registry token", 0},
		{"GitHubTokenOfAnNPMRegistryIsNamedOnce", "//npm.pkg.github.com/:_auth" + "Token=ghp_" + random, "GitHub token", 0},
		{"NPMRegistryTokenFromAVariable", "//r.example/:_auth" + "Token=${NPM_TOKEN_OF_THE_REGISTRY_2}", "", 0},
		{"NPMRegistryTokenPlaceholder", "//r.example/:_auth" + "Token=REPLACE_WITH_YOUR_REGISTRY_TOKEN", "", 0},
		{"CodeAssigningAFieldNamedAsTheKey", "_auth" + "Token = Convert.ToBase64String(bytes);", "", 0},
		{"PlaceholderToken", "ghp_" + strings.Repeat("x", 36), "", 0},
		{"ShortToken", "ghp_" + random[:20], "", 0},
		{"HeaderAlone", begin + "\nand later a hash " + hexText, "", 0},
		{"PublicKey", "-----BEGIN PUBLIC KEY-----\n" + bodyLine, "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			matches := secretform.Find(tt.text)
			if tt.wantForm == "" {
				if len(matches) != 0 {
					t.Errorf("Find() = %+v; want none", matches)
				}
				return
			}
			if len(matches) != 1 || matches[0].Form != tt.wantForm || matches[0].Line != tt.wantLine {
				t.Errorf("Find() = %+v; want one %s at line %d", matches, tt.wantForm, tt.wantLine)
			}
		})
	}

	// A fixture allowed by its fingerprint stays allowed where a record quotes it, and no other key passes with it.
	plain := secretform.Find(openSSH + "\n" + bodyLine + "\n" + hexText + "\n")
	quoted := secretform.Find("> " + openSSH + "\n> " + bodyLine + "\n> " + hexText + "\n")
	other := secretform.Find(openSSH + "\n" + bodyLine + "\n" + random + "\n")
	if len(plain) != 1 || len(quoted) != 1 || len(other) != 1 {
		t.Fatalf("Find() = %+v, %+v and %+v; want one match each", plain, quoted, other)
	}
	if plain[0].Fingerprint != quoted[0].Fingerprint || plain[0].Fingerprint == other[0].Fingerprint {
		t.Errorf("fingerprints = %s, quoted %s, of another key %s; want the first two equal and the third not",
			plain[0].Fingerprint, quoted[0].Fingerprint, other[0].Fingerprint)
	}
}

package crd_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// msgShellName is the message of the rules that refuse, in an env a box is
// given, a variable a shell keeps for itself.
const msgShellName = "bash or dash keeps this name for itself"

var (
	// shellNames are the variables bash or dash keeps for itself, the engine's
	// envref.shellNames, which TestShellNamesFollowTheEngine reads from the
	// engine's source.
	shellNames = []string{
		"BASHOPTS", "BASHPID", "BASH_ALIASES", "BASH_ARGC", "BASH_ARGV", "BASH_CMDS", "BASH_COMMAND",
		"BASH_LINENO", "BASH_MONOSECONDS", "BASH_SOURCE", "BASH_SUBSHELL", "BASH_VERSINFO", "DIRSTACK",
		"EPOCHREALTIME", "EPOCHSECONDS", "EUID", "FUNCNAME", "GROUPS", "HISTCMD", "LINENO", "OPTIND", "PPID",
		"RANDOM", "SECONDS", "SHELLOPTS", "SHLVL", "SRANDOM", "UID", "_",
	}
	// plainNames are names beside them that a box's environment may hold: what
	// mksh alone keeps, a variable bash reads and hands on, one of the refused
	// names in another case, and one with more after it.
	plainNames = []string{"COLUMNS", "USER_ID", "BASH_ENV", "uid", "UID_MAP", "__"}
)

// shellNamePlaces are the envs the rule holds in: those a box's environment
// is assembled from (runEnvPlaces), and a model provider's, an LLMProvider's
// and a platform's, which a run on the provider gets too.
var shellNamePlaces = append(slices.Clone(runEnvPlaces),
	runEnvPlace{
		name: "an LLMProvider's env", at: "spec.env[0].name",
		crewlet: "providers.llm." + providerName + ".env",
		give: func(namespace, object, variable string) client.Object {
			p := llmProvider(namespace, object)
			p.Spec.Env = providerEnv(variable)
			return p
		},
	},
	runEnvPlace{
		name: "a platform provider's env", at: "spec.platformLLMProviders[0].env[0].name",
		crewlet: "providers.llm." + platformProviderName + ".env",
		give: func(namespace, object, variable string) client.Object {
			c := engineClass(namespace, object)
			c.Spec.PlatformLLMProviders = []v1.PlatformLLMProvider{platformProviderWithEnv(variable)}
			return c
		},
	},
)

// platformProviderName is the name of the platform provider of
// platformProviderWithEnv.
const platformProviderName = "platform"

// providerEnv is an LLMProvider's spec.env giving each of variables, read from
// a Secret.
func providerEnv(variables ...string) []v1.SecretEnvVar {
	env := make([]v1.SecretEnvVar, len(variables))
	for i, name := range variables {
		env[i] = v1.SecretEnvVar{Name: name, ValueFrom: fromSecret("provider-env", "value")}
	}
	return env
}

// platformProviderWithEnv is a platform provider, Claude Code on a key, whose
// env gives each of variables, read from a Secret of the platform's.
func platformProviderWithEnv(variables ...string) v1.PlatformLLMProvider {
	key := v1.NamespacedSecretKeyReference{Namespace: platformKeyNS, Name: "platform-llm", Key: apiKeyKey}
	env := make([]v1.NamespacedSecretEnvVar, len(variables))
	for i, name := range variables {
		env[i] = v1.NamespacedSecretEnvVar{Name: name, ValueFrom: v1.NamespacedSecretValueSource{SecretKeyRef: key}}
	}
	return v1.PlatformLLMProvider{
		Name: platformProviderName, Harness: v1.HarnessClaudeCode, Model: claudeModel,
		Auth: v1.PlatformLLMProviderAuth{Mode: v1.HarnessAuthAPIKey, APIKeySecretRef: key}, Env: env,
	}
}

// TestShellNamesValidation covers the API's refusal of a variable a shell
// keeps for itself, in each env a box is given: each is refused, with the
// rule's message, at the variable's own name, and the names beside them are
// taken.
func TestShellNamesValidation(t *testing.T) {
	namespace := newNamespace(t)
	for i, place := range shellNamePlaces {
		for j, variable := range shellNames {
			t.Run(variable+" in "+place.name+" is refused", func(t *testing.T) {
				err := k8sClient.Create(ctx, place.give(namespace, fmt.Sprintf("sr%d-%02d", i, j), variable))
				expect(t, err, msgShellName)
				if !strings.Contains(err.Error(), place.at+": ") {
					t.Errorf("refused elsewhere than at %s: %v", place.at, err)
				}
			})
		}
		for j, variable := range plainNames {
			t.Run(variable+" in "+place.name+" is accepted", func(t *testing.T) {
				expect(t, k8sClient.Create(ctx, place.give(namespace, fmt.Sprintf("sa%d-%02d", i, j), variable)), "")
			})
		}
	}
}

package agentutil

import "testing"

func TestResolveClaudeArtifactEnv(t *testing.T) {
	t.Run("default enables artifacts when neither overrides nor baseEnv opinion exists", func(t *testing.T) {
		dec := ResolveClaudeArtifactEnv(nil, []string{"PATH=/usr/bin", "CLAUDE_CODE_ARTIFACT=", "CLAUDE_CODE_DISABLE_ARTIFACT=   "})
		if dec.DisabledByFlag || dec.ArtifactValue != "1" {
			t.Fatalf("got %+v, want {DisabledByFlag:false ArtifactValue:1}", dec)
		}
	})

	t.Run("same-map truthy disable overrides CLAUDE_CODE_ARTIFACT", func(t *testing.T) {
		dec := ResolveClaudeArtifactEnv(map[string]string{
			"CLAUDE_CODE_ARTIFACT":         "1",
			"CLAUDE_CODE_DISABLE_ARTIFACT": "yes",
		}, nil)
		if !dec.DisabledByFlag || dec.ArtifactValue != "" {
			t.Fatalf("got %+v, want {DisabledByFlag:true ArtifactValue:''}", dec)
		}
	})

	t.Run("falsy disable in overrides re-enables even when baseEnv disables", func(t *testing.T) {
		dec := ResolveClaudeArtifactEnv(
			map[string]string{"CLAUDE_CODE_DISABLE_ARTIFACT": "0"},
			[]string{"CLAUDE_CODE_DISABLE_ARTIFACT=1"},
		)
		if dec.DisabledByFlag || dec.ArtifactValue != "1" {
			t.Fatalf("got %+v, want {DisabledByFlag:false ArtifactValue:1}", dec)
		}
	})

	t.Run("blank overrides fall through to baseEnv opinion", func(t *testing.T) {
		decZero := ResolveClaudeArtifactEnv(
			map[string]string{"CLAUDE_CODE_ARTIFACT": "  "},
			[]string{"CLAUDE_CODE_ARTIFACT=false"},
		)
		if decZero.DisabledByFlag || decZero.ArtifactValue != "0" {
			t.Fatalf("got %+v, want {DisabledByFlag:false ArtifactValue:0}", decZero)
		}

		decDis := ResolveClaudeArtifactEnv(
			map[string]string{"CLAUDE_CODE_DISABLE_ARTIFACT": ""},
			[]string{"CLAUDE_CODE_DISABLE_ARTIFACT=true"},
		)
		if !decDis.DisabledByFlag {
			t.Fatalf("got %+v, want DisabledByFlag=true", decDis)
		}
	})

	t.Run("baseEnv slice applies last non-blank opinion", func(t *testing.T) {
		dec := ResolveClaudeArtifactEnv(nil, []string{
			"CLAUDE_CODE_DISABLE_ARTIFACT=1",
			"CLAUDE_CODE_DISABLE_ARTIFACT=0",
		})
		if dec.DisabledByFlag || dec.ArtifactValue != "1" {
			t.Fatalf("got %+v, want {DisabledByFlag:false ArtifactValue:1}", dec)
		}

		decDis := ResolveClaudeArtifactEnv(nil, []string{
			"CLAUDE_CODE_ARTIFACT=1",
			"CLAUDE_CODE_DISABLE_ARTIFACT=on",
			"CLAUDE_CODE_ARTIFACT=",
		})
		if !decDis.DisabledByFlag {
			t.Fatalf("got %+v, want DisabledByFlag=true", decDis)
		}
	})
}

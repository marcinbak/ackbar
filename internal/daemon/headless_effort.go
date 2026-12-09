package daemon

import (
	"path/filepath"
	"strings"
	"time"

	"ackbar/internal/agent"
)

func (s *Server) populateResolvedEffort(sess *Session) {
	if sess == nil || sess.Deleted || !s.isLocalHost(sess.Host) {
		return
	}
	if reg := s.PluginRegistry(); reg != nil {
		if p, ok := reg.Get(sess.Agent); ok && !p.Capabilities().SupportsEffortLevel {
			sess.ResolvedEffort = ""
			return
		}
	}
	sess.ResolvedEffort = s.resolveSessionEffort(sess)
}

func (s *Server) resolveSessionEffort(sess *Session) string {
	if sess == nil {
		return ""
	}
	resolvedModel := sess.ResolvedModel
	if resolvedModel == "" {
		resolvedModel = s.resolveSessionModel(sess)
	}
	return s.resolveSessionEffortWithModel(sess, resolvedModel)
}

func (s *Server) resolveSessionEffortWithModel(sess *Session, resolvedModel string) string {
	if sess == nil {
		return ""
	}
	if reg := s.PluginRegistry(); reg != nil {
		if p, ok := reg.Get(sess.Agent); ok && !p.Capabilities().SupportsEffortLevel {
			return ""
		}
	}

	if explicit := agent.NormalizeEffort(sess.Effort); explicit != "" {
		return explicit
	}

	if s.headless != nil {
		if rt := agent.NormalizeEffort(s.headless.GetRuntimeEffort(sess.ID)); rt != "" {
			return rt
		}
	}

	tailEffort, tailModTime := s.resolveTranscriptTailEffort(sess)
	if tailEffort = agent.NormalizeEffort(tailEffort); tailEffort != "" {
		if sess.EngineType == EngineHeadless && !sess.MetadataUpdatedAt.IsZero() && sess.MetadataUpdatedAt.After(tailModTime) {
			if p3 := s.resolveSettingsEffort(sess, resolvedModel); p3 != "" {
				return p3
			}
		}
		return tailEffort
	}

	return s.resolveSettingsEffort(sess, resolvedModel)
}

func (s *Server) resolveTranscriptTailEffort(sess *Session) (string, time.Time) {
	if sess.NativeID == "" {
		return "", time.Time{}
	}
	reg := s.PluginRegistry()
	if reg == nil {
		return "", time.Time{}
	}
	er, ok := reg.AsEffortResolver(sess.Agent)
	if !ok {
		return "", time.Time{}
	}

	home := s.effectiveHomeDir()
	acc := s.resolveAccountRecord(sess.Agent, sess.AccountID)
	var accCfgDir string
	if acc != nil && acc.ConfigDir != "" {
		accCfgDir = acc.ConfigDir
		if strings.HasPrefix(accCfgDir, "~/") && home != "" {
			accCfgDir = filepath.Join(home, accCfgDir[2:])
		}
	}

	return er.ResolveArtifactEffort(home, accCfgDir, sess.Cwd, sess.NativeID)
}

func (s *Server) resolveSettingsEffort(sess *Session, resolvedModel string) string {
	reg := s.PluginRegistry()
	if reg == nil {
		return ""
	}
	er, ok := reg.AsEffortResolver(sess.Agent)
	if !ok {
		return ""
	}

	home := s.effectiveHomeDir()
	acc := s.resolveAccountRecord(sess.Agent, sess.AccountID)
	return agent.NormalizeEffort(er.ResolveWorkspaceEffort(home, sess.Cwd, acc, resolvedModel))
}

func firstNormalizedEffort(raw map[string]interface{}, keys ...string) string {
	for _, k := range keys {
		if e, ok := raw[k].(string); ok {
			if norm := agent.NormalizeEffort(e); norm != "" {
				return norm
			}
		}
	}
	return ""
}

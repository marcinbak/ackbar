package daemon

import (
	"encoding/json"
	"net/http"
	"strings"

	apischema "ackbar/internal/schema"
)

func (s *Server) handleSchema(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	doc, err := apischema.Build(r.URL.Query().Get("scope"))
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": err.Error(),
		})
		return
	}

	prettyVal := strings.TrimSpace(r.URL.Query().Get("pretty"))
	pretty := strings.EqualFold(prettyVal, "true") || prettyVal == "1"

	var payload []byte
	if pretty {
		payload, err = json.MarshalIndent(doc, "", "  ")
	} else {
		payload, err = json.Marshal(doc)
	}
	if err != nil {
		http.Error(w, "Failed to encode schema", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(payload, '\n'))
}

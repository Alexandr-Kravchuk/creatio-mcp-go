package telemetry

import (
	"regexp"
	"strings"
	"sync"
)

// ServedContentMeter is clio's ServedContentMeter: what one process served the agent through get-guidance and
// get-tool-contract, stamped on every later telemetry event. A process that served nothing stamps nothing, because
// zeros would read as a session that cost nothing.
type ServedContentMeter struct {
	mu              sync.Mutex
	articles        map[string]bool
	guidanceAnswers int64
	guidanceReads   int64
	guidanceRereads int64
	guidanceBytes   int64
	contractReads   int64
	contractBytes   int64
	libraryVersion  string
}

// RecordGuidance counts one get-guidance answer. article is empty when no article was served (a catalog or a
// refusal): only the bytes count then. libraryVersion is passed for clio's own library alone.
func (m *ServedContentMeter) RecordGuidance(article, libraryVersion string, bytes int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.guidanceAnswers++
	m.guidanceBytes += bytes
	if strings.TrimSpace(article) != "" {
		m.guidanceReads++
		if m.articles[article] {
			m.guidanceRereads++
		}
		if m.articles == nil {
			m.articles = map[string]bool{}
		}
		m.articles[article] = true
	}
	if strings.TrimSpace(libraryVersion) != "" {
		m.libraryVersion = libraryVersion
	}
}

// RecordContract counts one get-tool-contract answer.
func (m *ServedContentMeter) RecordContract(bytes int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.contractReads++
	m.contractBytes += bytes
}

// plainLibraryVersion is TelemetryService.IsAllowedLibraryVersion: a Git source can claim clio's library id, so a
// version that is more than numbers is dropped.
var plainLibraryVersion = regexp.MustCompile(`^[0-9]{1,9}(\.[0-9]{1,9}){1,3}$`)

func (m *ServedContentMeter) attributes() []attribute {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.guidanceAnswers == 0 && m.contractReads == 0 {
		return nil
	}
	stamped := []attribute{intAttribute("guidance_reads", m.guidanceReads), intAttribute("guidance_rereads", m.guidanceRereads),
		intAttribute("guidance_bytes", m.guidanceBytes), intAttribute("contract_reads", m.contractReads),
		intAttribute("contract_bytes", m.contractBytes)}
	if plainLibraryVersion.MatchString(m.libraryVersion) {
		stamped = append(stamped, stringAttribute("guidance_library_version", m.libraryVersion))
	}
	return stamped
}

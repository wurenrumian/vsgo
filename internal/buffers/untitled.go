package buffers

import (
	"fmt"

	"github.com/egoist/mygo/ui/editor"
)

// NewUntitled allocates the lowest free untitled:N key as an empty draft.
func (m *Manager) NewUntitled() *Doc {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 1
	for {
		key := fmt.Sprintf("%s%d", UntitledKeyPrefix, n)
		if _, taken := m.docs[key]; !taken {
			buf := editor.NewBuffer("")
			buf.SetLanguage(editor.LanguageFor("untitled"))
			hash, n := stringDigest("")
			d := &Doc{
				Rel:       key,
				Buffer:    buf,
				State:     &editor.State{Buffer: buf, Label: untitledName(key)},
				savedHash: hash,
				savedLen:  n,
			}
			if m.docs == nil {
				m.docs = map[string]*Doc{}
			}
			m.docs[key] = d
			m.order = append(m.order, key)
			return d
		}
		n++
	}
}

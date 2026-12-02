package server

import (
	"crypto/sha256"
	"errors"
	"sort"
	"time"
)

// EnableLocalAccess opts this server into full same-user access. The secret
// must be held in an OS-user-private file, never exposed to other users,
// containers, or remote nodes. Network locality alone does not grant access.
// SDK-authored servers retain explicit scoped grants unless they opt in.
func (s *Server) EnableLocalAccess(token string) error {
	if len(token) < 32 || len(token) > 4096 {
		return errors.New("local access requires a protected random token")
	}

	for _, c := range token {
		if c < 33 || c > 126 {
			return errors.New("invalid local access token")
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.loggingIn {
		return errors.New("local access must be configured before Run")
	}

	if s.tunnel != nil {
		return errors.New("full-access local credentials cannot be combined with public tunneling")
	}

	if _, exists := s.clients[sha256.Sum256([]byte(token))]; exists {
		return errors.New("local token conflicts with an existing scoped client")
	}

	s.localDigest = sha256.Sum256([]byte(token))
	s.localEnabled = true

	return nil
}

// ConnectedNode is an observed live handshake, not a registered workload.
type ConnectedNode struct {
	Name        string    `json:"name"`
	ConnectedAt time.Time `json:"connected_at"`
}

// ConnectedNodes snapshots live handshakes; names are descriptive, not identities.
func (s *Server) ConnectedNodes() []ConnectedNode {
	s.mu.Lock()
	defer s.mu.Unlock()

	nodes := make([]ConnectedNode, 0, len(s.connectedNodes))
	for _, node := range s.connectedNodes {
		nodes = append(nodes, node)
	}

	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })

	return nodes
}

func (s *Server) trackNode(name string) func() {
	s.mu.Lock()
	s.nextSession++

	id := s.nextSession
	if s.connectedNodes == nil {
		s.connectedNodes = make(map[uint64]ConnectedNode)
	}

	s.connectedNodes[id] = ConnectedNode{Name: name, ConnectedAt: time.Now().UTC()}
	s.mu.Unlock()

	return func() { s.mu.Lock(); delete(s.connectedNodes, id); s.mu.Unlock() }
}

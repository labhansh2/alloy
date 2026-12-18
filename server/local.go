package server

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"sort"
	"time"

	"alloy/internal/localstate"
)

// Access specifies an additional resource access policy for WithAccess.
type Access struct{ sameUser bool }

// SameUser grants full resource access to holders of the protected local
// binding. Any process able to read it can bypass its own scoped grants.
func SameUser() Access { return Access{sameUser: true} }

// WithAccess configures one explicit access policy in New. SameUser requires a
// discovery name set with WithName and excludes public tunnels. Run reports
// invalid or repeated policies.
func WithAccess(policy Access) Option {
	return func(s *Server) {
		s.mu.Lock()
		defer s.mu.Unlock()

		if s.started || s.loggingIn {
			return
		}

		if s.sameUser || !policy.sameUser {
			s.invalidAccess = true
			return
		}

		s.sameUser = true
	}
}

// LocalGeneration returns this instance's same-user discovery generation after
// readiness, or an empty string if it never published successfully. Like Addr,
// it retains the last value after shutdown and does not indicate liveness.
func (s *Server) LocalGeneration() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.localGeneration
}

// Keep the plaintext only until publication. The reservation outlives HTTP
// shutdown so a successor cannot acquire the alias while stores are closing.
type publication struct {
	reservation *localstate.Reservation
	token       string
}

func (s *Server) reserveLocal() (*publication, error) {
	root, err := localstate.Root()
	if err != nil {
		return nil, err
	}

	r, err := localstate.Reserve(root, s.alias)
	if err != nil {
		return nil, err
	}

	return &publication{reservation: r, token: rand.Text() + rand.Text()}, nil
}

func (s *Server) installLocalDigest(token string) error {
	digest := sha256.Sum256([]byte(token))

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, exists := s.clients[digest]; exists {
		return errors.New("local token conflicts with an existing scoped client")
	}

	s.localDigest = &digest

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

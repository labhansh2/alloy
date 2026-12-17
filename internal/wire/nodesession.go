package wire

const (
	NodeSessionPath     = "/alloy/node"
	NodeSessionVersion  = 1
	MaxNodeSessionBytes = 4096
)

type NodeSessionMessage struct {
	Type    string `json:"type"`
	Version int    `json:"version"`
	Name    string `json:"name,omitempty"`
	Client  string `json:"client,omitempty"`
}

// Package eventdemo defines the event contract shared by the alpha nodes.
package eventdemo

const Subject = "alpha.message.v1"

type Message struct {
	Text string `json:"text"`
}

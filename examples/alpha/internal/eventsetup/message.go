// Package eventsetup registers the alpha event demos on an Alloy server.
package eventsetup

import (
	"alloy/examples/alpha/internal/eventdemo"
	"alloy/server"
)

func AddMessageClients(srv *server.Server, publisher, subscriber string) error {
	if publisher != "" {
		if err := srv.AddClient("event-publisher-node", server.Client{
			Token: publisher, Events: server.EventGrants{Publish: []string{eventdemo.Subject}},
		}); err != nil {
			return err
		}
	}

	if subscriber != "" {
		return srv.AddClient("event-subscriber-node", server.Client{
			Token: subscriber, Events: server.EventGrants{Subscribe: []string{eventdemo.Subject}},
		})
	}

	return nil
}

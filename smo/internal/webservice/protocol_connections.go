package webservice

import (
	"errors"
	"github.com/mmt/mmt-studio-gnb/smo/internal/protocolscope"
)

type connectionEvidence struct {
	ID            string `json:"id"`
	GNB           string `json:"gnb_id"`
	Interface     string `json:"interface"`
	Label         string `json:"label"`
	SHA256        string `json:"sha256"`
	DisplayFilter string `json:"display_filter"`
}

func (s *Server) connectionBinding(id, gnb, component, stream string) (protocolscope.Connection, protocolscope.Observation, error) {
	if s.deps.Topology != nil {
		for _, connection := range s.cfg.ProtocolConnections {
			if connection.ID != id {
				continue
			}
			if gnb != "" && gnb != connection.GNB {
				break
			}
			if err := connection.Resolve(s.deps.Topology.Snapshot()); err != nil {
				return connection, protocolscope.Observation{}, err
			}
			if observation, ok := connection.Binding(component, stream); ok {
				return connection, observation, nil
			}
		}
	}
	return protocolscope.Connection{}, protocolscope.Observation{}, errors.New("connection, owner or stream is not configured in this scope")
}

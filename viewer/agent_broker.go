package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/agentipc"
)

type agentBrokerProbe func(context.Context, string) error
type agentBrokerStart func(context.Context, string, []string) error

func (s *server) ensureAgentBroker(ctx context.Context) error {
	if s.agentBrokerBootstrap != nil {
		return s.agentBrokerBootstrap()
	}
	return s.ensureAgentBrokerWith(ctx, agentipc.Probe, startAgentBroker)
}

func (s *server) ensureAgentBrokerWith(ctx context.Context, probe agentBrokerProbe, start agentBrokerStart) error {
	s.agentBrokerMu.Lock()
	defer s.agentBrokerMu.Unlock()

	bounded, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return ensureAgentBroker(bounded, s.root, s.self, probe, start)
}

func ensureAgentBroker(ctx context.Context, root, self string, probe agentBrokerProbe, start agentBrokerStart) error {
	if err := probe(ctx, root); err == nil {
		return nil
	} else if errors.Is(err, agentipc.ErrProtocolMismatch) {
		return fmt.Errorf("existing sdtagent broker uses an incompatible IPC protocol: %w", err)
	}
	command, err := resolveCommand([]string{"sdtagent"}, self)
	if err != nil {
		return fmt.Errorf("locate sdtagent: %w", err)
	}
	if err := start(ctx, root, command); err != nil {
		return err
	}
	if err := probe(ctx, root); err != nil {
		return fmt.Errorf("sdtagent did not expose a compatible project socket: %w", err)
	}
	return nil
}

func startAgentBroker(ctx context.Context, root string, command []string) error {
	if len(command) == 0 {
		return fmt.Errorf("sdtagent command is empty")
	}
	output, err := runMutator(ctx, command[0], root, append(command[1:], "task", "broker", "start")...)
	if err != nil {
		if output = strings.TrimSpace(output); output != "" {
			return fmt.Errorf("start sdtagent task broker: %w: %s", err, output)
		}
		return fmt.Errorf("start sdtagent task broker: %w", err)
	}
	return nil
}

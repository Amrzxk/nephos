package dns

import (
	"context"
	"io"
	"log/slog"
)

// Service holds what every VPC's resolver shares.
type Service struct {
	source  Source
	forward *forwarder
}

// New creates the resolver service, which forwards to the appliance's own
// resolvers.
func New(source Source) *Service {
	return &Service{source: source, forward: &forwarder{servers: systemServers, timeout: upstreamTimeout}}
}

// Resolver answers the instances of one VPC.
type Resolver struct {
	service     *Service
	workspaceID string
	vpcID       string
}

// Resolver returns the resolver of one VPC.
func (s *Service) Resolver(workspaceID, vpcID string) *Resolver {
	return &Resolver{service: s, workspaceID: workspaceID, vpcID: vpcID}
}

// Respond returns the response to one query that arrived over network ("udp"
// or "tcp"), or nil when it deserves none.
func (r *Resolver) Respond(ctx context.Context, network string, query []byte) []byte {
	result, err := answer(ctx, r.service.source, r.workspaceID, r.vpcID, query)
	if err == nil && result.forward {
		result.message, err = r.service.forward.exchange(ctx, network, query)
	}
	if err != nil {
		if ctx.Err() == nil {
			// Without the name: what a learner looks up stays out of the log.
			slog.Debug("DNS query failed", slog.String("vpc_id", r.vpcID), slog.Any("error", err))
		}
		return serverFailure(query)
	}
	return result.message
}

// RespondFramed serves one query of a TCP connection.
func (r *Resolver) RespondFramed(ctx context.Context, conn io.ReadWriter) error {
	query, err := readFramed(conn)
	if err != nil {
		return err
	}
	response := r.Respond(ctx, "tcp", query)
	if response == nil {
		return io.ErrUnexpectedEOF
	}
	return writeFramed(conn, response)
}

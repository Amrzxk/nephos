package dns

import (
	"encoding/binary"
	"fmt"

	"golang.org/x/net/dns/dnsmessage"
)

// respond builds a response without records. question is nil when the query's
// own could not be read.
func respond(query dnsmessage.Header, question *dnsmessage.Question, code dnsmessage.RCode) (reply, error) {
	return build(query, question, code, nil)
}

// respondRecord answers with record when the question asks for its type, and
// with an empty answer otherwise, because the name exists.
func respondRecord(query dnsmessage.Header, question *dnsmessage.Question, zone string, recordType dnsmessage.Type, record dnsmessage.ResourceBody) (reply, error) {
	if question.Type != recordType && question.Type != dnsmessage.TypeALL {
		return respondNegative(query, question, zone, false)
	}
	return build(query, question, dnsmessage.RCodeSuccess, func(b *dnsmessage.Builder) error {
		if err := b.StartAnswers(); err != nil {
			return err
		}
		header := dnsmessage.ResourceHeader{Name: question.Name, Class: dnsmessage.ClassINET, TTL: answerTTL}
		switch body := record.(type) {
		case *dnsmessage.AResource:
			return b.AResource(header, *body)
		case *dnsmessage.PTRResource:
			return b.PTRResource(header, *body)
		}
		return fmt.Errorf("unsupported record type %s", recordType)
	})
}

// respondNegative says that the name does not exist, or, when nxdomain is
// false, that it exists without a record of this type. The SOA record lets a
// resolver cache that (RFC 2308).
func respondNegative(query dnsmessage.Header, question *dnsmessage.Question, zone string, nxdomain bool) (reply, error) {
	code := dnsmessage.RCodeSuccess
	if nxdomain {
		code = dnsmessage.RCodeNameError
	}
	return build(query, question, code, func(b *dnsmessage.Builder) error {
		if err := b.StartAuthorities(); err != nil {
			return err
		}
		owner, err := dnsmessage.NewName(zone)
		if err != nil {
			return err
		}
		return b.SOAResource(dnsmessage.ResourceHeader{Name: owner, Class: dnsmessage.ClassINET, TTL: answerTTL}, dnsmessage.SOAResource{
			NS: dnsmessage.MustNewName("ns.compute.internal."), MBox: dnsmessage.MustNewName("hostmaster.compute.internal."),
			Serial: 1, Refresh: 3600, Retry: 900, Expire: 604800, MinTTL: answerTTL,
		})
	})
}

func build(query dnsmessage.Header, question *dnsmessage.Question, code dnsmessage.RCode, records func(*dnsmessage.Builder) error) (reply, error) {
	builder := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: query.ID, Response: true, OpCode: query.OpCode,
		RecursionDesired: query.RecursionDesired, RecursionAvailable: code != dnsmessage.RCodeRefused, RCode: code})
	builder.EnableCompression()
	if question != nil {
		if err := builder.StartQuestions(); err != nil {
			return reply{}, fmt.Errorf("build DNS response: %w", err)
		}
		if err := builder.Question(*question); err != nil {
			return reply{}, fmt.Errorf("build DNS response: %w", err)
		}
	}
	if records != nil {
		if err := records(&builder); err != nil {
			return reply{}, fmt.Errorf("build DNS response: %w", err)
		}
	}
	message, err := builder.Finish()
	if err != nil {
		return reply{}, fmt.Errorf("build DNS response: %w", err)
	}
	return reply{message: message}, nil
}

// serverFailure answers a query whose real answer could not be obtained.
func serverFailure(query []byte) []byte {
	var parser dnsmessage.Parser
	header, err := parser.Start(query)
	if err != nil {
		return nil
	}
	var question *dnsmessage.Question
	if parsed, err := parser.Question(); err == nil {
		question = &parsed
	}
	response, err := respond(header, question, dnsmessage.RCodeServerFailure)
	if err != nil {
		return nil
	}
	return response.message
}

func messageID(message []byte) uint16 { return binary.BigEndian.Uint16(message) }

// withID copies message and replaces its ID, the first two bytes.
func withID(message []byte, id uint16) []byte {
	changed := append([]byte(nil), message...)
	binary.BigEndian.PutUint16(changed, id)
	return changed
}

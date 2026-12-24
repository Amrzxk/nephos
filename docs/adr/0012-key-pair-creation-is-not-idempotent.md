# ADR-0012: Key pair creation is not idempotent

- **Status:** Accepted
- **Date:** 2026-12-24
- **Amends:** [ADR-0008](0008-rest-openapi-api-not-aws-compatible.md), for one operation

## Context

ADR-0008 says that create calls accept an `Idempotency-Key` header and that a retry with the same key returns the original result for 24 hours. Nephos does this by storing the complete response in SQLite.

Creating a key pair returns a private key. Nephos promises, as AWS does, that this key is returned once and never stored. Both rules can't hold for this call: a replay needs the stored private key.

## Options considered

### Option A: store the response, encrypted or for a shorter time
- Pros: every create behaves the same.
- Cons: the private key is on disk after all, next to anything that could decrypt it. It teaches the wrong lesson about key pairs.

### Option B: accept the header and replay without the private key
- Pros: the retry succeeds.
- Cons: the client believes it holds a usable key pair and has no private key. This is a silent failure.

### Option C: accept the header and ignore it
- Pros: no special case for generic clients.
- Cons: it promises a replay that never comes; the retry fails as a duplicate.

### Option D: refuse the header on this one call
- Pros: nothing secret is stored, and the exception is visible. AWS's `CreateKeyPair` has no client token either.
- Cons: a lost response needs a manual delete and create.

## Decision

`POST /v1/workspaces/{workspace}/key-pairs` takes no `Idempotency-Key`. A request that carries one is refused with `InvalidParameterValue` before anything is created. The response is sent with `Cache-Control: no-store`, and the private key is never written to the database, an event or a log.

Clients send the request once. If the response is lost, a second create answers `InvalidKeyPair.Duplicate`; the learner deletes the key pair and creates it again.

Every other create, including key pair **import**, which carries only a public key, keeps ADR-0008's rule. A future call that returns a secret once follows this ADR.

## Consequences

- Positive: "never stored" is literally true and testable.
- Negative / costs: generic clients, such as the M9 Terraform provider, must not send the header on this call.
- Follow-ups: none.

## Validation

- A unit test searches every database file for the private key after a create; `tests/key-pair-smoke.sh` searches the whole appliance volume and its logs.
- The API contract test fails if this operation offers `Idempotency-Key`, or if any schema other than the create response has a `private_key`.

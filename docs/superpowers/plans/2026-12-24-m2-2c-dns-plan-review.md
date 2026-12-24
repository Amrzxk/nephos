# M2 slice 2C (VPC DNS): plan review

**Date:** 2026-12-24. Checked against the code, a run in the fixture appliance,
and AWS's [VPC DNS](https://docs.aws.amazon.com/vpc/latest/userguide/vpc-dns.html)
and [resolver](https://docs.aws.amazon.com/vpc/latest/userguide/AmazonDNS-concepts.html)
pages. It refines item 8 of the [M2 plan](2026-11-13-m2-real-machines.md).

**Goal:** `curl http://ip-10-0-1-4.local-1.compute.internal` works from another
instance in the VPC, without an internet gateway.

## Decision by the maintainer

`enable_dns_hostnames` defaults to **false** and `enable_dns_support` to
**true**, as in AWS and Terraform (the plan said true for both). Private names
resolve only while both are true, as AWS documents. Both can be changed later,
because meeting this is one of the planned lessons (`dns-hostnames` in
[LABS](../../LABS.md)). VPCs created before this slice get the same defaults.

## Problems found

| # | Problem | Resolution |
|---|---|---|
| D1 | With `--network none`, Podman silently ignores a container's DNS settings, so instances have an empty `/etc/resolv.conf` | The AMI ships one: `nameserver 169.254.169.253` and `search local-1.compute.internal`. That address is the same in every VPC, so nothing has to be set per instance, and a learner's edits survive a restart. EC2 names base+2 there; both addresses answer |
| D2 | Podman copies the appliance's hosts file into every instance and adds `host.docker.internal` with the appliance's address, names an EC2 instance does not know | `base_hosts_file = "none"` and `host_containers_internal_ip = "none"` in the appliance's `containers.conf` |
| D3 | `github.com/miekg/dns` v1, the plan's library, only gets specific fixes and will be archived | `golang.org/x/net/dns/dnsmessage`, by the Go team and already an indirect dependency. It parses and builds messages; Nephos needs only questions, A, PTR and SOA |
| D4 | Forwarding everything would send names of private machines to the learner's DNS provider, and Docker Desktop's resolver would answer for `host.docker.internal` | Nothing under `.internal`, no single-label host name and no reverse lookup of a private address is forwarded. They get NXDOMAIN |
| D5 | Found while testing: cloud-init looks for package mirrors named after the Availability Zone (`local-1b.clouds.archive.ubuntu.com`), which do not exist. With an unreachable upstream resolver, each name took 4 s and delayed user data by 8 s | The AMI names Ubuntu's standard mirrors, so cloud-init looks up nothing during boot. `tests/dns-smoke.sh` boots an instance with a dead upstream resolver |

## Resolved open points

| Open point | Resolution |
|---|---|
| Addresses | UDP and TCP port 53 on 169.254.169.253 and VPC base+2. IPAM already reserves base+2 in every subnet. The router owns both with labels, as it does the metadata address |
| Where the code lives | `internal/network/dns` (ARCHITECTURE §13): a pure question-to-answer part and a forwarder. `vpcsvc` runs its sockets next to the metadata listener, so a VPC is `available` only when both serve |
| Where answers come from | The database, per query. An attribute change therefore applies to the next query, there is nothing to reconcile, and the VPC's generation and state do not change |
| `ip-a-b-c-d.local-1.compute.internal` | An A record when an instance in this VPC has that address, also while it is stopped, because it keeps the address. Otherwise NXDOMAIN. Another type for an existing name gets an empty answer |
| Reverse lookups | PTR for the address of an instance in this VPC, under the same two attributes |
| `enable_dns_support` false | Every query gets REFUSED. AWS says only that queries do not succeed; refusing makes the cause visible at once instead of after a timeout |
| Negative answers | With an SOA record, so that resolvers may cache them for 60 s, the TTL of all answers |
| Forwarding | The appliance's own resolvers, read from its `/etc/resolv.conf` for each query. The message passes unchanged except for a fresh ID; 2 s per server, two servers, then SERVFAIL. Truncated answers pass through and the client retries over TCP |
| Limits | AWS allows 1024 packets per second to link-local services. Nephos bounds concurrent work instead: 64 queries per instance and 256 per VPC over UDP (more are dropped, as in AWS), and 32 TCP connections per instance |
| API | `enable_dns_support` and `enable_dns_hostnames` on create and on the VPC; `PATCH /vpcs/{id}` changes either or both |
| CLI | `vpc create --enable-dns-hostnames` and `vpc modify <vpc> --enable-dns-hostnames=false`. `vpc list` and `describe` show both |
| Instances launched before this slice | They keep their root, whose `/etc/resolv.conf` is empty. Launch a new instance, or add the two lines by hand |

## Tests

- Answers: a table over names, types, attributes, foreign addresses, malformed
  messages and names that must never be forwarded.
- Forwarder: fake upstreams for success, a wrong ID, a timeout with a second
  server, truncation and TCP.
- Service, store, API and CLI: defaults, create, change, replay and the
  migration.
- Integration, in real namespaces: two VPCs with the same addresses resolve
  only their own instances, on both resolver addresses, over UDP and TCP; the
  service follows a recreated namespace; deletion leaves nothing.
- `tests/dns-smoke.sh`: the goal above on real instances, both attributes, a
  forwarded public name when the runner has one, a boot with an unreachable
  upstream resolver, and an appliance restart.

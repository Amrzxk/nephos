# The built-in AMI: Ubuntu 24.04 as a system container (ADR-0004) with sshd
# and cloud-init configured for the Nephos IMDS. The fixes below come from
# SP1 and SP4 (docs/spikes/); each one prevented a plausible-but-wrong result.
#
# Two clean builds give the same image ID, and CI checks it (`make ami-check`).
# The base image is pinned by digest, packages come from the Ubuntu archive as
# it was at APT_SNAPSHOT, and `make ami` dates files with SOURCE_DATE_EPOCH,
# the same moment. docs/DEVELOPMENT.md says how to move all three forward.
ARG APT_SNAPSHOT=20261223T000000Z
ARG SOURCE_DATE_EPOCH=1797984000

FROM ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09 AS base

# The snapshot service needs HTTPS, and the base image has no CA certificates.
# Nothing of this stage enters the AMI.
FROM base AS certificates
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates

FROM base
ARG APT_SNAPSHOT

ENV DEBIAN_FRONTEND=noninteractive
ENV container=podman

# Installing packages also writes what differs on every build: logs, a cache,
# and two identities. SSH host keys and the machine ID belong to an instance,
# so sshd and systemd create them on first boot; baked in, every instance
# would share them. systemd wants an empty /etc/machine-id for that.
RUN --mount=type=bind,from=certificates,source=/etc/ssl/certs/ca-certificates.crt,target=/run/snapshot-ca.crt \
    set -- -o APT::Snapshot="$APT_SNAPSHOT" -o Acquire::https::CaInfo=/run/snapshot-ca.crt -o Acquire::Retries=5 \
    && apt-get "$@" update && apt-get "$@" install -y --no-install-recommends \
        systemd systemd-sysv dbus sudo \
        openssh-server openssh-client cloud-init \
        iproute2 iputils-ping nftables ca-certificates libcap2-bin \
        curl less lsb-release vim-tiny \
    && rm -rf /var/lib/apt/lists/* /var/cache/ldconfig/aux-cache \
        /var/log/alternatives.log /var/log/dpkg.log /var/log/apt/* \
    && rm -f /etc/ssh/ssh_host_* /var/lib/dbus/machine-id \
    && : > /etc/machine-id

# Podman's defaults exclude CAP_NET_RAW. Ubuntu's ping file capability would
# make exec fail before it can use an unprivileged ICMP socket. The runtime
# enables ping_group_range only inside each isolated instance namespace.
RUN setcap -r /usr/bin/ping \
    && test -z "$(getcap /usr/bin/ping)"

# Podman userns=auto prevents _apt from calling setgroups successfully.
RUN printf 'APT::Sandbox::User "root";\n' > /etc/apt/apt.conf.d/99-nephos-userns

# These units expect hardware that a system container deliberately lacks
# (RISKS T2). Masking them keeps a genuinely failed unit meaningful.
RUN systemctl mask \
        systemd-udevd.service systemd-udev-trigger.service \
        systemd-udevd-kernel.socket systemd-udevd-control.socket \
        systemd-modules-load.service systemd-timesyncd.service \
        systemd-random-seed.service systemd-firstboot.service \
        sys-kernel-debug.mount sys-kernel-config.mount \
        sys-kernel-tracing.mount dev-hugepages.mount \
        e2scrub_reap.service

# cloud-init reads the Nephos IMDS at 169.254.169.254 inside the VPC
# (ARCHITECTURE §5.1) with its Ec2 datasource. DataSourceNephos.py only makes
# that datasource use IMDSv2 tokens, as on EC2; datasource_pkg_list is
# cloud-init's hook for such modules, so the package itself stays unmodified.
# The stock metadata wait is sized for a real cloud; Nephos serves IMDS from
# the instance's own VPC router, so a reachable service answers in under a
# millisecond and an unreachable one should cost seconds, not minutes.
#
# The name must sort after Ubuntu's 90_dpkg.cfg, whose datasource_list would
# win otherwise, so the build checks the merged configuration.
#
# The hostname is set at container creation (SP4: the instance cannot change
# it), so cloud-init keeps it. The ENI is configured by the createRuntime hook
# before PID 1 starts, so cloud-init's network stage has nothing to do and
# `netplan apply` would only fail.
#
# Without a mirror, cloud-init looks up names made of the Availability Zone,
# which do not exist, and an offline learner waits seconds for each.
COPY DataSourceNephos.py /usr/local/lib/python3.12/dist-packages/nephos_cloudinit/
RUN printf '%s\n' \
    'datasource_pkg_list: [ nephos_cloudinit ]' \
    'datasource_list: [ Nephos, None ]' \
    'datasource:' \
    '  Ec2:' \
    '    metadata_urls: [ "http://169.254.169.254" ]' \
    '    timeout: 1' \
    '    max_wait: 3' \
    'preserve_hostname: true' \
    'network: {config: disabled}' \
    'apt:' \
    '  primary:' \
    '    - {arches: [amd64], uri: "http://archive.ubuntu.com/ubuntu"}' \
    '    - {arches: [default], uri: "http://ports.ubuntu.com/ubuntu-ports"}' \
    '  security:' \
    '    - {arches: [amd64], uri: "http://security.ubuntu.com/ubuntu"}' \
    '    - {arches: [default], uri: "http://ports.ubuntu.com/ubuntu-ports"}' \
    > /etc/cloud/cloud.cfg.d/99-nephos.cfg \
    && python3 -c "\
from cloudinit import sources, util;\
cfg = util.read_conf_with_confd('/etc/cloud/cloud.cfg');\
found = sources.list_sources(cfg['datasource_list'], [sources.DEP_FILESYSTEM, sources.DEP_NETWORK], cfg['datasource_pkg_list'] + ['cloudinit.sources']);\
names = [c.__name__ for c in found];\
assert names == ['DataSourceNephos', 'DataSourceNone'], names"

# ds-identify runs before cloud-init and, in a container, finds no recognised
# platform and disables cloud-init before it looks at the datasource above
# (SP4 finding 2). Forcing the policy is the documented escape hatch.
RUN printf 'policy: enabled,found=all,maybe=all,notfound=enabled\n' \
      > /etc/cloud/ds-identify.cfg \
    && rm -f /etc/cloud/cloud-init.disabled \
    && systemctl enable cloud-init-local.service cloud-init.service \
                        cloud-config.service cloud-final.service

# cc_install_hotplug runs `udevadm control --reload-rules`, which fails because
# udev is masked, and one failing module makes `cloud-init status` report an
# error. A cloud.cfg.d overlay cannot remove it: cloud-init merges lists by
# appending (SP4 finding 3). So every module list in cloud.cfg itself is
# filtered, and the build fails if the module survives.
RUN python3 -c "\
import yaml;\
path = '/etc/cloud/cloud.cfg';\
cfg = yaml.safe_load(open(path));\
name = lambda m: m if isinstance(m, str) else (m[0] if isinstance(m, list) else m.get('name'));\
drop = {'install_hotplug'};\
keys = ['cloud_init_modules', 'cloud_config_modules', 'cloud_final_modules'];\
[cfg.__setitem__(k, [m for m in cfg.get(k, []) if name(m) not in drop]) for k in keys if k in cfg];\
open(path, 'w').write(yaml.safe_dump(cfg, default_flow_style=False))" \
    && ! grep -q install_hotplug /etc/cloud/cloud.cfg

# Key-only SSH with no default passwords (RISKS S4). Learners reach sshd from
# other instances in M2 and through nx-edge from M3.
RUN mkdir -p /etc/ssh/sshd_config.d \
    && printf '%s\n' \
       'PasswordAuthentication no' \
       'KbdInteractiveAuthentication no' \
       'PermitRootLogin no' \
       'UseDNS no' \
       > /etc/ssh/sshd_config.d/10-nephos.conf

# Host keys are generated on first boot. Ubuntu ships
# ExecStartPre=/usr/sbin/sshd -t, and drop-ins append, so the empty assignment
# resets the list first; otherwise the check runs before any key exists. Socket
# activation is off: under ssh.socket the port opens before sshd can fail,
# which would be a readiness signal that lies.
RUN mkdir -p /etc/systemd/system/ssh.service.d \
    && printf '%s\n' \
       '[Service]' \
       'ExecStartPre=' \
       'ExecStartPre=/usr/bin/ssh-keygen -A' \
       'ExecStartPre=/usr/sbin/sshd -t' \
       > /etc/systemd/system/ssh.service.d/10-nephos-hostkeys.conf \
    && systemctl disable ssh.socket \
    && systemctl enable ssh.service

# The VPC's DNS server, at the address that is the same in every VPC. Podman
# writes no resolver file for a container without a network, so this one stays,
# and so do a learner's edits to it.
COPY resolv.conf /etc/resolv.conf

STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]

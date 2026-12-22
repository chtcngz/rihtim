# A separate Docker engine reachable only over SSH, for redis_ssh_e2e_test.go.
FROM docker:29.1.4-dind
RUN apk add --no-cache --upgrade openssh-client-default openssh-server && ssh-keygen -A
RUN printf 'PermitRootLogin prohibit-password\nPasswordAuthentication no\nAllowStreamLocalForwarding yes\nAllowTcpForwarding yes\nAuthorizedKeysFile /root/.ssh/authorized_keys\n' >/etc/ssh/sshd_config

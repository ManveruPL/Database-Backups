FROM alpine:3.21

RUN apk add --no-cache \
    openssh-server \
    openssh-sftp-server \
    mysql-client \
    mariadb-connector-c \
    gzip \
    bash \
  && adduser -D -s /bin/sh backup \
  && echo 'backup:ssh-test-pass' | chpasswd \
  && mkdir -p /home/backup/.ssh /home/backup/tmp /var/run/sshd \
  && chown -R backup:backup /home/backup/.ssh /home/backup/tmp \
  && chmod 700 /home/backup/.ssh \
  && ssh-keygen -A \
  && sed -i 's/#PasswordAuthentication yes/PasswordAuthentication yes/' /etc/ssh/sshd_config \
  && sed -i 's/#PubkeyAuthentication yes/PubkeyAuthentication yes/' /etc/ssh/sshd_config \
  && sed -i 's/^AllowTcpForwarding.*/AllowTcpForwarding yes/' /etc/ssh/sshd_config \
  && (grep -q '^Subsystem sftp' /etc/ssh/sshd_config || echo 'Subsystem sftp /usr/lib/ssh/sftp-server' >> /etc/ssh/sshd_config) \
  && sed -i 's/^Subsystem\s\+sftp.*/Subsystem sftp \/usr\/lib\/ssh\/sftp-server/' /etc/ssh/sshd_config

# Also skip client SSL verification for Alpine's MariaDB client connecting to MySQL 8.0 default self-signed cert inside test network
RUN mkdir -p /etc/my.cnf.d \
  && printf "[client]\nssl-verify-server-cert=0\n" > /etc/my.cnf.d/testenv.cnf

EXPOSE 22

CMD ["/usr/sbin/sshd", "-D", "-e"]

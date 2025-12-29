FROM golang:1.24-alpine

# Remove sensitive files and unnecessary binaries
RUN rm -rf /etc/shadow \
    && rm -rf /root/.ash_history /root/.profile \
    && rm -rf /bin/su /bin/mount /bin/umount /sbin/mount /sbin/umount \
    && mkdir -p /app

# Overwrite passwd and group with minimal versions (only nobody user)
RUN echo "nobody:x:65534:65534:nobody:/:/sbin/nologin" > /etc/passwd \
    && echo "nogroup:x:65534:" > /etc/group

# Note: /etc/hosts and /etc/hostname are read-only mounts by Docker buildkit
# They will be overridden by Docker at runtime anyway, so we can't modify them here

# Remove potentially sensitive files
RUN rm -f /etc/apk/repositories \
    && rm -rf /var/cache/apk/* \
    && rm -rf /usr/local/go/src/cmd \
    && rm -rf /usr/local/go/test

WORKDIR /app

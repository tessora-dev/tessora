FROM localhost/tessora-minority:local
COPY storage/boot /boot-vm
COPY guest/init storage/probe /overlay/
RUN cd /overlay && sed -i 's|^exec su-exec postgres postgres |exec sh /probe su-exec postgres postgres |' init && \
    grep -q '^exec sh /probe ' init && chmod +x init && find init probe | cpio -o -H newc | gzip >> /guest.gz

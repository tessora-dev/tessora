FROM localhost/tessora-drill-vm:local
RUN sed -i 's/hostfwd=tcp:127.0.0.1:$3-:6222/hostfwd=tcp:127.0.0.1:$3-:6222,hostfwd=tcp:127.0.0.1:$5-:4222/' /boot-vm

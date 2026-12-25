# Stand-in for services/agent-server in the Kubernetes e2e tests. agent-runner
# only needs GET /status on 3284 to call a sandbox ready; 2375 and 8000 let the
# tests probe the NetworkPolicy and port forwards. It cannot run conversations.
FROM busybox:1.37

RUN mkdir /www && echo ok > /www/status
COPY --chmod=755 entrypoint.sh /entrypoint.sh

# agent-runner passes `goose serve` arguments, which the script ignores.
ENTRYPOINT ["/entrypoint.sh"]

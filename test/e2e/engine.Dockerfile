# The engine image the e2e suites run their Companies on: Crewlet's, which ships no harness,
# with a stand-in for each of their seats' (docs/guides/harnesses.md): Claude Code, and in
# box-pods.sh Kimi Code. The engine finds them and cannot start them, so no turn here reaches
# a model.
ARG ENGINE_IMAGE
FROM ${ENGINE_IMAGE}
COPY --chmod=0755 <<'STANDIN' /usr/local/bin/claude
#!/no/interpreter
STANDIN
COPY --chmod=0755 <<'STANDIN' /usr/local/bin/kimi
#!/no/interpreter
STANDIN

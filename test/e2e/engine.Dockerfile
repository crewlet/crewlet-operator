# The engine image the e2e suites run their Companies on: Crewlet's, which ships no harness,
# with a stand-in for Claude Code, their seats' (docs/guides/harnesses.md). The engine finds
# it and cannot start it, so no turn here reaches a model.
ARG ENGINE_IMAGE
FROM ${ENGINE_IMAGE}
COPY --chmod=0755 <<'STANDIN' /usr/local/bin/claude
#!/no/interpreter
STANDIN

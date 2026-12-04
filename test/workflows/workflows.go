// Package workflows holds the workflows to what GitHub cannot check for them:
// the order release.yml's jobs run in, and what each image scan needs to run.
// GitHub accepts a workflow that gets either wrong, and it first fails, or
// silently stops guarding, on a release tag. These tests read the workflows
// instead, so a change that breaks one fails on its pull request.
package workflows

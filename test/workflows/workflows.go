// Package workflows holds the workflows to what GitHub cannot check for them:
// the order release.yml's jobs run in, that publish.yml publishes only a
// commit of main with the rights its callers grant and points nobody at an
// image whose signature the registry does not show, and what each image scan
// needs to run. GitHub accepts a workflow that gets any of them wrong, and it
// first fails, or silently stops guarding, on a push to main or a release
// tag. These tests read the workflows
// instead, so a change that breaks one fails on its pull request.
package workflows

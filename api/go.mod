module github.com/crewlet/crewlet-operator/api

// The go line is a floor every importer inherits, so it is set to the floor
// of this module's own dependencies (k8s.io/apimachinery declares go 1.26.0)
// rather than to the operator's toolchain: a consumer on Go 1.26 can import
// the types without raising its own go line. The toolchain line applies only
// when this module is the main module, so working in api/ still uses the
// newest Go.
go 1.27.0

toolchain go1.27.5

require (
	k8s.io/api v0.38.0
	k8s.io/apimachinery v0.38.0
)

require (
	github.com/fxamacker/cbor/v2 v2.9.4 // indirect
	github.com/go-logr/logr v1.4.4 // indirect
	github.com/x448/float16 v0.8.4 // indirect
	go.yaml.in/yaml/v2 v2.4.4 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	gopkg.in/inf.v0 v0.9.1 // indirect
	k8s.io/klog/v2 v2.140.0 // indirect
	k8s.io/utils v0.0.0-20260626114624-be93311217bd // indirect
	sigs.k8s.io/json v0.0.0-20250730193827-2d320260d730 // indirect
	sigs.k8s.io/randfill v1.0.0 // indirect
	sigs.k8s.io/structured-merge-diff/v7 v7.0.1 // indirect
)

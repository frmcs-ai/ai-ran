module github.com/mmt/mmt-studio-gnb

go 1.25.0

require (
	github.com/beevik/etree v1.6.0
	github.com/flosch/pongo2/v6 v6.1.0
	github.com/go-chi/chi/v5 v5.3.0
	github.com/google/uuid v1.6.0
	github.com/ishidawataru/sctp v0.0.0-20251114114122-19ddcbc6aae2
	github.com/makemytechnology/asn1go v0.0.0-00010101000000-000000000000
	github.com/makemytechnology/nfapigen v0.0.0
	github.com/mmt/mmt-studio-gnb/libs/fsm v0.0.0-00010101000000-000000000000
	github.com/oapi-codegen/runtime v1.4.1
	github.com/openconfig/goyang v1.6.3
	github.com/openconfig/ygot v0.34.0
	github.com/santhosh-tekuri/jsonschema/v6 v6.0.3
	golang.org/x/crypto v0.52.0
	golang.org/x/sys v0.45.0
	google.golang.org/grpc v1.80.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/apapsch/go-jsonmerge/v2 v2.0.0 // indirect
	github.com/golang/glog v1.2.5 // indirect
	github.com/google/go-cmp v0.7.0 // indirect
	github.com/kylelemons/godebug v1.1.0 // indirect
	github.com/openconfig/gnmi v0.14.1 // indirect
	github.com/rogpeppe/go-internal v1.14.1 // indirect
	go.opentelemetry.io/otel v1.43.0 // indirect
	go.opentelemetry.io/otel/sdk/metric v1.43.0 // indirect
	golang.org/x/exp v0.0.0-20250218142911-aa4b98e5adaa // indirect
	golang.org/x/net v0.54.0 // indirect
	golang.org/x/text v0.37.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20260401024825-9d38bb4040a9 // indirect
	google.golang.org/protobuf v1.36.11 // indirect
)

replace github.com/makemytechnology/asn1go => ./codecs/tools/asn1go

replace github.com/makemytechnology/nfapigen => ./codecs/tools/nfapigen

replace github.com/mmt/mmt-studio-gnb/libs/fsm => ./libs/fsm

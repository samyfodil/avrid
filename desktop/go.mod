module github.com/samyfodil/avrid/desktop

go 1.27.0

require (
	github.com/samyfodil/avrid v0.4.0
	github.com/samyfodil/avrid/host v0.4.0
	github.com/samyfodil/warp v0.3.1-0.20261227031758-9c129680196d
	golang.org/x/tools v0.53.0
)

require (
	connectrpc.com/connect v1.21.1 // indirect
	github.com/go-webgpu/goffi v0.6.10 // indirect
	github.com/go-webgpu/webgpu v0.6.3 // indirect
	github.com/gogpu/gpucontext v0.32.3 // indirect
	github.com/gogpu/gputypes v0.9.3 // indirect
	github.com/gogpu/naga v0.22.11 // indirect
	github.com/gogpu/wgpu v0.35.15 // indirect
	github.com/planetscale/vtprotobuf v0.6.1-0.20260702190614-8ae5a48058df // indirect
	github.com/samyfodil/jit v0.2.0 // indirect
	github.com/samyfodil/wazy v0.10.0 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	google.golang.org/protobuf v1.36.11 // indirect
)

replace (
	github.com/samyfodil/avrid => ../
	github.com/samyfodil/avrid/host => ../host
)

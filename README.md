# Radio access network

The [distributed unit](odu/), [central unit](ocu/), [RIC](ric/) and [SMO](smo/) implement the railway radio stack. The [Makefile](Makefile) defines the Go and C build targets.

## Run a focused test

```sh
cd libs/fsm
go test ./...
```

For DPDK builds, run `git submodule update --init` from the repository root to fetch upstream DPDK 25.11.

## License

Copyright MakeMyTechnology. Original project code is licensed under [GNU GPL version 3 only](LICENSE) (`GPL-3.0-only`). Third-party software, schemas, and protocol definitions retain their respective copyright notices and terms. Component revisions are recorded in [SOURCE-REVISIONS.json](SOURCE-REVISIONS.json).

O-RAN artifacts marked SCCL are distributed under the [Standards Collaboration Copyright License](licenses/O-RAN-SCCL-1.0.pdf).

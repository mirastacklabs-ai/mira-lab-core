# Course fixtures

Small courses for the runtime-course tests. They need no rdma images.

- `alpha`: one lab without a `course:` field, so it takes the loading course. `course.yaml` has
  `core: ">=0.1.0"` and C2 keys (`vm`, `show_allowlist`) that C1 must ignore.
- `beta`: `m1-hello` declares `course: beta`. It is a second course whose `m1` collides with alpha's; it also has `m2-world`.
- `badmatch`: a lab declaring `course: alpha` inside course `badmatch`; loading it fails.
- `incompat`: `core: ">=99.0.0"`, so no released core can install it.
- `hostonly`: every C2 field (`teacher`, `show_allowlist`, `vm`, `telemetry`), one dashboard and one lab with telemetry on.
- `v020`: a course as v0.2.0 shipped it, with an unknown key. It must load and run unchanged.

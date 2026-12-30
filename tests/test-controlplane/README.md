# ControlPlane composition tests

Renders `apis/ctp/composition.yaml` for one ControlPlane per case and asserts what it composes. The program prints the
cases as CompositionTests in an `items` array. Run them with `up test run tests/test-controlplane`.

- `main.go` turns a case into a CompositionTest, `fixtures.go` has what the cases share.
- `basic.go` starts with `basic`, the smallest XR, whole. `backup.go`, `license.go`, `addons.go`, `k8gb.go` and
  `argocd.go` have one case per feature or branch.
- `full.go` has the XR with every add-on on, in the states it goes through. `fullresources.go` has each of the 55
  resources it composes in full, so a new or changed resource is changed there.
- `exact.go` has the helpers for expectations that also fail on a surplus key or resource.

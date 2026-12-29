# ControlPlane composition tests

Renders `apis/ctp/composition.yaml` against ControlPlane XR fixtures and asserts the
composed resources. `test/__main__.py` wraps each case in a CompositionTest and prints the
`items` array. Run with `up test run tests/test-controlplane`.

- `test/_cases.py`: one entry per feature or branch; `basic` is the smallest XR, whole.
- `test/_full.py`: the XR with every add-on on. Its `RESOURCES` has each of the 51 composed
  resources in full, so a new or changed resource is changed there.
- `test/_exact.py`: helpers for expectations that also fail on a surplus key or resource.

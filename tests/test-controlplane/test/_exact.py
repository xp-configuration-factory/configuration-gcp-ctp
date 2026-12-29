"""Expectations that also fail on a surplus key.

assertResources matches maps as subsets, so a key that nobody named stays unseen.
"""


class SET:
    """A value that has to be there but isn't pinned: the chart versions that Renovate updates.
    A class, since a deepcopy keeps it the same object."""


KEYS = '(sort(keys(@)))'


def exact(value):
    """`value`, with the complete set of keys pinned on every map in it."""
    if isinstance(value, dict):
        out = {KEYS: sorted(value)}
        for key, val in value.items():
            if val is SET:
                out[f'(length({key}) > `0`)'] = True
            else:
                out[key] = exact(val)
        return out
    if isinstance(value, list):
        return [exact(val) for val in value]
    if not isinstance(value, (str, int)):
        # Anything else is printed as something that may match every value.
        raise TypeError(f'{value!r} is no value of a manifest')
    return value


def metadata(name, namespace, annotations):
    """The identity of a composed resource. An expectation is matched by its annotations, but
    a surplus one doesn't break the match, so their keys are pinned beside them."""
    return {'name': name,
            'namespace': namespace,
            'annotations': annotations,
            '(sort(keys(annotations)))': sorted(annotations)}


def resource_refs(resources):
    """The XR's spec.crossplane.resourceRefs for exactly these (apiVersion, kind, name), in the
    order Crossplane writes them. A list matches only as a whole, so a resource too many and
    one too few both fail."""
    return [{'apiVersion': api_version, 'kind': kind, 'name': name}
            for api_version, kind, name in sorted(resources, key=''.join)]

Admission webhook
=======================

Admission webhook is responsible for

1. determine whether the pod should be processed by luna-manager, i.e., whether the incoming pod is a luna-pod
2. if not a luna-pod, add appropriate scheduling constraint to the pod so that it won't run in luna-nodes.
3. if a luna-pod, determine whether the pod should run under bin-selection or bin-packing, and add corresponding labels/nodeSelectors so that luna-manager can scale up the cluster accordingly.

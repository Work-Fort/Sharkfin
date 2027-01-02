// SPDX-License-Identifier: Apache-2.0
package domain

// ServiceCardKey is the metadata key holding the read-only card of a message
// (`service_card` of a send, checked by pkg/daemon). Clients cannot set it
// directly.
const ServiceCardKey = "service_card"

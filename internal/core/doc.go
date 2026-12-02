// SPDX-License-Identifier: AGPL-3.0-or-later

// Package core holds the types and the pure decision logic of Bootpilot.
//
// It performs no I/O and imports nothing from the provider implementation packages
// (internal/inventory, internal/boottarget, internal/installer, internal/reporter). See
// docs/adr/0001-provider-architecture.md; scripts/check-core-imports.sh enforces the rule.
package core

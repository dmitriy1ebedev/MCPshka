package mcpserver

// Thin re-exports of handlers that live in their own packages (were seven
// one-line files).

import (
	"mcpshka/internal/tooldef"
	"mcpshka/internal/tools/capabilities"
	"mcpshka/internal/tools/health"
	"mcpshka/internal/tools/projectops"
	"mcpshka/internal/tools/recovery"
)

var (
	candidateCleanupAdmission = projectops.CleanupAdmission
	toolAliasesRU             = capabilities.AliasesRU
	clientRefusalCode         = recovery.ClientRefusalCode
	failureMetadata           = tooldef.FailureMetadata
	mergeStateBackupHealth    = health.MergeStateBackup
	startManagedWorkflow      = projectops.StartManagedWorkflow
	managedServices           = projectops.ManagedServices
	offboxTest                = projectops.OffboxTest
	wireOffbox                = projectops.WireOffbox
)

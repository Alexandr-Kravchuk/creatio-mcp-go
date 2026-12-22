package main

import "testing"

func TestInstallProcessBuilderReservationAndAnnotations(t *testing.T) {
	if !pkgWriteReserveBuild("tenant-a") || pkgWriteReserveBuild("tenant-a") || !pkgWriteReserveBuild("tenant-b") {
		t.Fatal("one configuration build per target, compile-creatio's included")
	}
	pkgWriteReleaseBuild("tenant-a")
	pkgWriteReleaseBuild("tenant-b")
	if !pkgWriteReserveBuild("tenant-a") {
		t.Fatal("a released target must accept a new build")
	}
	pkgWriteReleaseBuild("tenant-a")
	if got := annotationsOf(processInstallTool); got.ReadOnly || !got.Destructive || !got.Idempotent || got.OpenWorld {
		t.Fatalf("annotations %#v", got)
	}
	if !requiresConfirmation(processInstallTool) {
		t.Fatal("install-process-builder writes and must not run by its raw name")
	}
}

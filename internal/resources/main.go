// Command resources embeds Windows metadata without a C or Windows SDK.
package main

import (
	"bytes"
	_ "embed"
	"log"
	"os"

	"github.com/tc-hib/winres"
	"github.com/tc-hib/winres/version"
	"github.com/wlyzqm/SuSearch/internal/release"
)

//go:embed SuSearch.manifest
var manifestTemplate []byte

//go:embed SuSearch.ico
var iconData []byte

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
func main() {
	manifest := bytes.ReplaceAll(manifestTemplate, []byte("@VERSION@"), []byte(release.Version))
	var set winres.ResourceSet
	check(set.Set(winres.RT_MANIFEST, winres.ID(1), winres.LCIDDefault, manifest))
	icon, err := winres.LoadICO(bytes.NewReader(iconData))
	check(err)
	check(set.SetIcon(winres.ID(1), icon))
	var info version.Info
	check(info.Set(0x804, version.ProductName, "SuSearch"))
	check(info.Set(0x804, version.FileDescription, "SuSearch"))
	check(info.Set(0x804, version.OriginalFilename, "ZColin_SuSearch.exe"))
	check(info.Set(0x804, version.InternalName, "ZColin_SuSearch"))
	info.SetFileVersion(release.Version)
	info.SetProductVersion(release.Version)
	set.SetVersionInfo(info)
	out, err := os.Create("resources_windows_amd64.syso")
	check(err)
	check(set.WriteObject(out, winres.ArchAMD64))
	check(out.Close())
}

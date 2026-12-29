package version

// Version is the app version. Release builds override it at build time with:
//
//	-ldflags "-X gunter-overlay/internal/version.Version=v1.2.3"
var Version = "0.1.0-dev"

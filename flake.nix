{
  description = "cue: voice + screenshot feedback overlay and automated PR pipeline";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixpkgs-unstable";
  };

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAllSystems (pkgs: rec {
        cue = pkgs.buildGoModule {
          pname = "cue";
          version = self.shortRev or self.dirtyShortRev or "dev";
          src = ./server;
          subPackages = [ "cmd/cue" ];
          vendorHash = null;
          env.CGO_ENABLED = 0;
          ldflags = [
            "-s"
            "-w"
            "-X main.version=${self.shortRev or "dev"}"
          ];
          meta.mainProgram = "cue";
        };
        default = cue;
      });

      nixosModules.default = import ./nix/nixos.nix self;

      devShells = forAllSystems (
        pkgs:
        let
          inherit (pkgs.stdenv.hostPlatform) isLinux system;
        in
        if isLinux then
          let
            androidPkgs = import nixpkgs {
              inherit system;
              config = {
                allowUnfree = true;
                android_sdk.accept_license = true;
              };
            };
            androidComposition = androidPkgs.androidenv.composeAndroidPackages {
              platformVersions = [
                "34"
                "35"
                "36"
              ];
              buildToolsVersions = [
                "34.0.0"
                "35.0.0"
                "36.0.0"
              ];
              abiVersions = [
                "arm64-v8a"
                "x86_64"
              ];
              includeEmulator = false;
              includeNDK = false;
            };
            androidSdk = "${androidComposition.androidsdk}/libexec/android-sdk";
          in
          {
            default = androidPkgs.mkShell {
              packages = with androidPkgs; [
                go
                gopls
                jdk17
                gradle
                android-tools
                ffmpeg-headless
                androidComposition.androidsdk
              ];

              ANDROID_HOME = androidSdk;
              ANDROID_SDK_ROOT = androidSdk;
              JAVA_HOME = androidPkgs.jdk17.home;
              GRADLE_OPTS = "-Dorg.gradle.project.android.aapt2FromMavenOverride=${androidSdk}/build-tools/36.0.0/aapt2";
            };
          }
        else
          {
            default = pkgs.mkShell {
              packages = with pkgs; [
                go
                gopls
                ffmpeg-headless
              ];
            };
          }
      );
    };
}

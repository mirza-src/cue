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
      mkAndroidEnv =
        system:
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
          gradleOpts = "-Dorg.gradle.project.android.aapt2FromMavenOverride=${androidSdk}/build-tools/36.0.0/aapt2";
        in
        {
          inherit
            androidPkgs
            androidComposition
            androidSdk
            gradleOpts
            ;
        };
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

      apps = forAllSystems (
        pkgs:
        let
          inherit (pkgs.stdenv.hostPlatform) isLinux system;
        in
        if isLinux then
          let
            env = mkAndroidEnv system;
            inherit (env)
              androidPkgs
              androidComposition
              androidSdk
              gradleOpts
              ;
            androidEnvExports = ''
              export ANDROID_HOME="${androidSdk}"
              export ANDROID_SDK_ROOT="${androidSdk}"
              export JAVA_HOME="${androidPkgs.jdk17.home}"
              export GRADLE_OPTS="${gradleOpts}"
            '';
            mkApp =
              name: runtimeInputs: text:
              let
                app = androidPkgs.writeShellApplication {
                  inherit name runtimeInputs text;
                };
              in
              {
                type = "app";
                program = nixpkgs.lib.getExe app;
              };
          in
          {
            apk = mkApp "cue-apk"
              [
                androidPkgs.jdk17
                androidPkgs.gradle
                androidComposition.androidsdk
              ]
              ''
                ${androidEnvExports}
                (cd android && ./gradlew assembleRelease)
                mkdir -p dist
                cp android/app/build/outputs/apk/release/app-release.apk dist/cue.apk
                ls -lh dist/cue.apk
              '';

            install = mkApp "cue-install"
              [
                androidPkgs.jdk17
                androidPkgs.gradle
                androidComposition.androidsdk
                androidPkgs.android-tools
              ]
              ''
                ${androidEnvExports}
                if [ "''${SKIP_BUILD:-}" != "1" ] || [ ! -f dist/cue.apk ]; then
                  (cd android && ./gradlew assembleRelease)
                  mkdir -p dist
                  cp android/app/build/outputs/apk/release/app-release.apk dist/cue.apk
                  ls -lh dist/cue.apk
                fi
                adb install -r dist/cue.apk
              '';

            test = mkApp "cue-test"
              [
                androidPkgs.jdk17
                androidPkgs.gradle
                androidComposition.androidsdk
                androidPkgs.go
              ]
              ''
                ${androidEnvExports}
                (cd android && ./gradlew testDebugUnitTest) && (cd server && go test ./...)
              '';

            dev = mkApp "cue-dev"
              [
                androidPkgs.jdk17
                androidPkgs.gradle
                androidComposition.androidsdk
                androidPkgs.android-tools
              ]
              ''
                ${androidEnvExports}
                (cd android && ./gradlew installDebug) && adb shell am start -n dev.mirza.cue/.ui.MainActivity
              '';
          }
        else
          { }
      );

      devShells = forAllSystems (
        pkgs:
        let
          inherit (pkgs.stdenv.hostPlatform) isLinux system;
        in
        if isLinux then
          let
            env = mkAndroidEnv system;
            inherit (env)
              androidPkgs
              androidComposition
              androidSdk
              gradleOpts
              ;
          in
          {
            default = androidPkgs.mkShell {
              packages = with androidPkgs; [
                go
                gopls
                gnumake
                jdk17
                gradle
                android-tools
                ffmpeg-headless
                androidComposition.androidsdk
              ];

              ANDROID_HOME = androidSdk;
              ANDROID_SDK_ROOT = androidSdk;
              JAVA_HOME = androidPkgs.jdk17.home;
              GRADLE_OPTS = gradleOpts;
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

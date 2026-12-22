self:
{
  config,
  lib,
  options,
  pkgs,
  ...
}:
let
  inherit (lib)
    mkEnableOption
    mkIf
    mkOption
    types
    ;
  cfg = config.services.cue;
  json = pkgs.formats.json { };

  defaultSettings = {
    listen = "127.0.0.1:${toString cfg.port}";
    data_dir = cfg.dataDir;
  };
  configFile = json.generate "cue-config.json" (lib.recursiveUpdate defaultSettings cfg.settings);

  hasReverseProxy = lib.hasAttrByPath [ "services" "reverse-proxy" "routes" ] options;

  servicePath = lib.concatStringsSep ":" (
    [
      (lib.makeBinPath (
        [
          pkgs.bash
          pkgs.coreutils
          pkgs.ffmpeg-headless
          pkgs.gh
          pkgs.git
          pkgs.gnugrep
        ]
        ++ lib.optional (cfg.whisperPackage != null) cfg.whisperPackage
      ))
    ]
    ++ cfg.extraPath
  );
in
{
  options.services.cue = {
    enable = mkEnableOption "cue voice + screenshot feedback daemon";

    package = mkOption {
      type = types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.cue;
      description = "The cue package to run.";
    };

    user = mkOption {
      type = types.str;
      default = config.host.primaryUser or "mirza";
      description = "User account under which the cue daemon runs.";
    };

    group = mkOption {
      type = types.str;
      default = "users";
      description = "Group under which the cue daemon runs.";
    };

    port = mkOption {
      type = types.port;
      default = 8787;
      description = "Local TCP port that cue listens on.";
    };

    dataDir = mkOption {
      type = types.str;
      default = "/var/lib/cue";
      description = "Directory where cue stores captures, database state, and isolated git worktrees.";
    };

    route = mkOption {
      type = types.str;
      default = "/cue";
      description = "Path prefix registered with services.reverse-proxy.routes.";
    };

    reverseProxy.enable = mkOption {
      type = types.bool;
      default = true;
      description = "Expose cue via services.reverse-proxy when available.";
    };

    environmentFile = mkOption {
      type = types.nullOr types.str;
      default = null;
      example = "/var/lib/cue/secrets.env";
      description = "Optional systemd EnvironmentFile containing secrets (tokens, API keys).";
    };

    whisperPackage = mkOption {
      type = types.nullOr types.package;
      default = pkgs.whisper-cpp or null;
      description = "Optional whisper-cpp package added to the service PATH for local transcription.";
    };

    settings = mkOption {
      inherit (json) type;
      default = { };
      description = ''
        Freeform JSON configuration passed via --config. Merged with default
        listen ("127.0.0.1:<port>") and data_dir (<dataDir>) values.
      '';
    };

    extraPath = mkOption {
      type = types.listOf types.str;
      default = [
        "/home/${cfg.user}/.nix-profile/bin"
        "/etc/profiles/per-user/${cfg.user}/bin"
        "/run/current-system/sw/bin"
        "/run/wrappers/bin"
      ];
      description = "Additional PATH entries appended for locating coding-agent CLIs and user tools.";
    };
  };

  config = lib.mkMerge [
    (mkIf cfg.enable {
      systemd.tmpfiles.rules = [
        "d ${cfg.dataDir} 0750 ${cfg.user} ${cfg.group} -"
      ];

      systemd.services.cue = {
        description = "cue voice + screenshot feedback daemon";
        after = [ "network-online.target" ];
        wants = [ "network-online.target" ];
        wantedBy = [ "multi-user.target" ];

        environment = {
          HOME = "/home/${cfg.user}";
          PATH = lib.mkForce servicePath;
        };

        serviceConfig = {
          ExecStart = "${lib.getExe cfg.package} serve --config ${configFile}";
          User = cfg.user;
          Group = cfg.group;
          WorkingDirectory = cfg.dataDir;
          Restart = "on-failure";
          RestartSec = "5s";
          Nice = 10;
        }
        // lib.optionalAttrs (cfg.environmentFile != null) {
          EnvironmentFile = "-${cfg.environmentFile}";
        };
      };
    })

    (lib.optionalAttrs hasReverseProxy {
      services.reverse-proxy.routes.${cfg.route} = mkIf (cfg.enable && cfg.reverseProxy.enable) {
        to = "127.0.0.1:${toString cfg.port}";
        strip = true;
      };
    })
  ];
}

# NixOS module for TgNotifBot: systemd service + optional AmneziaWG netns VPN.
#
# The VPN scheme mirrors deploy/vpn/ scripts: the bot runs inside a private
# network namespace ("tgawg") whose default route is DIRECT (via a veth to the
# host), while the AWG tunnel carries ONLY the CIDRs listed in
# vpn.tunnelCidrs (default: Telegram ranges + the resolver IPs). This makes
# the schedule site (rasp.dmami.ru) structurally unable to enter the tunnel:
# today's IP, tomorrow's IP — always direct. Fail-closed for the tunnel: if
# it goes down, DNS (through the tunnel) stops and the bot halts instead of
# leaking.
{ self }:

{ config, lib, pkgs, ... }:
with lib;

let
  cfg = config.services.tgnotifbot;
  vpnCfg = cfg.vpn;

  # Wrap the repo's bring-up/teardown scripts with the tools they need on
  # PATH. amneziawg-go is included as the userspace fallback awg-quick uses
  # if the kernel module is missing.
  # --- AmneziaWG tooling -------------------------------------------------
  # nixpkgs (на момент лока сервера) даёт kernel-модуль 3.0.20260731-02 —
  # без AWG 3.1-параметров (RandomTrailers, DisableCookies...) на уровне
  # netlink. Пинним kernel-модуль тега 3.1 (hash сверён с tarball тега).
  awgKernelModule = config.boot.kernelPackages.amneziawg.overrideAttrs (old: {
    version = "3.1.20261113-02";
    # Патчи nixpkgs для 3.0-модуля уже включены в апстрим 3.1 — применять нельзя.
    patches = [ ];
    src = pkgs.fetchFromGitHub {
      owner = "amnezia-vpn";
      repo = "amneziawg-linux-kernel-module";
      rev = "v3.1.20261113-02";
      hash = "sha256-kchxG+8mbXAMxBKo3TZikHuUhJhpNwq5bpPsVKlwsF8=";
    };
  });

  # amneziawg-tools в nixpkgs — релиз v3.1.20260812: его парсер конфига ещё
  # не знает AWG 3.1-параметры (RandomTrailers, DisableCookies...), хотя
  # kernel-модуль этого тега их поддерживает. Пинним коммит master, который
  # их добавляет ("feat: add awg 3.1 params").
  amneziawgTools = pkgs.amneziawg-tools.overrideAttrs (old: {
    version = "3.1.20260812-unstable-20260812";
    src = pkgs.fetchFromGitHub {
      owner = "amnezia-vpn";
      repo = "amneziawg-tools";
      rev = "ee0f0a9aa34ff0a0da4b3433b9512781cfe02843";
      hash = "sha256-6GEb41ERhR0Hg3RbSyIHdXPSKaxugoFCmFS5S0UiZso=";
    };
  });

  netnsTools = with pkgs; [
    amneziawg-go
    amneziawgTools
    coreutils
    gawk
    gnugrep
    iproute2
    iptables
    iputils
    kmod
    procps
  ];
  wrapScript =
    name: path:
    pkgs.runCommand name { nativeBuildInputs = [ pkgs.makeWrapper ]; } ''
      install -Dm0755 ${path} $out/bin/${name}
      wrapProgram $out/bin/${name} \
        --prefix PATH : ${makeBinPath netnsTools}
    '';

  netnsUp = wrapScript "tgnotifbot-netns-up" "${self}/deploy/vpn/amnezia-netns-up.sh";
  netnsDown = wrapScript "tgnotifbot-netns-down" "${self}/deploy/vpn/amnezia-netns-down.sh";
in
{
  options.services.tgnotifbot = {
    enable = mkEnableOption "TgNotifBot — Telegram-бот расписания dmami";

    package = mkOption {
      type = types.package;
      default = self.packages.${pkgs.system}.default;
      defaultText = literalExpression "self.packages.<system>.default";
      description = "Пакет с бинарником tgnotifbot.";
    };

    tokenFile = mkOption {
      type = types.nullOr (types.either types.path types.str);
      default = null;
      description = ''
        Файл вида `BOT_TOKEN=<токен>`, подаётся как EnvironmentFile.
        Обычно это путь к sops-секрету.
      '';
    };

    logLevel = mkOption {
      type = types.str;
      default = "info";
      description = "NOTIF_LOG_LEVEL бота (debug, info, warn, error).";
    };

    dbPath = mkOption {
      type = types.str;
      default = "/var/lib/tgnotifbot/tgnotifbot.db";
      description = "Путь к SQLite-базе (StateDirectory=tgnotifbot).";
    };

    vpn = {
      enable = mkEnableOption ''
        запуск бота в приватном netns «tgawg» с туннелем AmneziaWG внутри.
        Схема: default route в netns — напрямую через veth; туннель получает
        только CIDR'ы из `vpn.tunnelCidrs` (Telegram + резолверы). Сайт
        расписания при любых сменах IP не может попасть в туннель.
      '';

      configFile = mkOption {
        type = types.nullOr (types.either types.path types.str);
        default = null;
        description = ''
          Путь к оригинальному клиентскому awg.conf (PrivateKey/Endpoint/AWG
          параметры). Обычно это sops-секрет (format = "binary").
        '';
      };

      tunnelCidrs = mkOption {
        type = types.listOf types.str;
        default = [
          # Telegram DC ranges (официальный список) + резолверы netns.
          "91.108.56.0/22"
          "91.108.4.0/22"
          "91.108.8.0/22"
          "91.108.12.0/22"
          "91.108.16.0/22"
          "91.108.20.0/22"
          "91.105.192.0/23"
          "149.154.160.0/20"
          "185.76.151.0/24"
          # 1.1.1.1/1.0.0.1 — nameserver'ы resolv.conf netns (шаг 6 up-скрипта).
          "1.1.1.1/32"
          "1.0.0.1/32"
        ];
        description = ''
          CIDR'ы, которые уходят в туннель (заменяют AllowedIPs в
          санитизированной копии конфига). Всё остальное — default'ом
          напрямую. Сюда обязательно должны входить резолверы из resolv.conf
          netns (1.1.1.1/32, 1.0.0.1/32), иначе бот не сможет разрешать имена.
        '';
      };
    };
  };

  config = mkIf cfg.enable {
    assertions = [
      {
        assertion =
          cfg.tokenFile != null;
        message = "services.tgnotifbot.enable требует services.tgnotifbot.tokenFile (например, sops-секрет с BOT_TOKEN=...).";
      }
      {
        assertion = !vpnCfg.enable || vpnCfg.configFile != null;
        message = "services.tgnotifbot.vpn.enable требует services.tgnotifbot.vpn.configFile (обычно sops-секрет с awg.conf, format = binary).";
      }
    ];

    users.users.tgnotifbot = {
      isSystemUser = true;
      group = "tgnotifbot";
      home = "/var/lib/tgnotifbot";
      description = "TgNotifBot service user";
    };
    users.groups.tgnotifbot = { };

    boot = mkIf vpnCfg.enable {
      # out-of-tree kernel module (linuxPackages.amneziawg): `ip link ... type
      # amneziawg` внутри netns. Само загрузку беру на себя: boot.kernelModules
      # в boot-путь (systemd-modules-load) — но НЕ на switch (там работает
      # старое /lib/modules); загрузка модуля происходит в tgnotifbot-netns
      # up-скрипте (plain modprobe, фолбэк `modprobe -d` на дерево
      # текущей системы).
      extraModulePackages = [ awgKernelModule ];
      kernel.sysctl."net.ipv4.ip_forward" = 1;
    };

    systemd.services.tgnotifbot = {
      description = "TgNotifBot — Telegram notifications for dmami schedule";
      wantedBy = [ "multi-user.target" ];
      wants = [ "network-online.target" ];
      after = [ "network.target" ] ++ optional vpnCfg.enable "tgnotifbot-netns.service";
      requires = optionals vpnCfg.enable [ "tgnotifbot-netns.service" ];

      serviceConfig = {
        User = "tgnotifbot";
        Group = "tgnotifbot";
        StateDirectory = "tgnotifbot";
        WorkingDirectory = "/var/lib/tgnotifbot";
        ExecStart = "${cfg.package}/bin/tgnotifbot";
        Environment = [
          "NOTIF_DB=${cfg.dbPath}"
          "NOTIF_LOG_LEVEL=${cfg.logLevel}"
        ];
        EnvironmentFile = optional (cfg.tokenFile != null) (toString cfg.tokenFile);
        Restart = "always";
        RestartSec = "5s";
      } // optionalAttrs vpnCfg.enable {
        NetworkNamespacePath = "/run/netns/tgawg";
        # systemd NetworkNamespacePath не делает бинд-монты /etc/netns/<ns>/*,
        # как `ip netns exec`: подкладываем resolv.conf netns (1.1.1.1,
        # 1.0.0.1) как /etc/resolv.conf процесса. Файл создаёт up-скрипт
        # (шаг 6), юнит стартует после него (requires + after).
        PrivateMounts = true;
        BindPaths = [ "/etc/netns/tgawg/resolv.conf:/etc/resolv.conf" ];
      };
    };

    systemd.services.tgnotifbot-netns = mkIf vpnCfg.enable {
      description = "TgNotifBot — AmneziaWG network namespace (tgawg)";
      wantedBy = [ "multi-user.target" ];
      wants = [ "network-online.target" ];
      after = [ "network-online.target" ];

      environment = {
        # Формат wg — через запятую (парсер awg не понимает пробелы между
        # CIDR'ами); up-скрипт заодно нормализует пробелы на запятые.
        TUNNEL_ROUTES = concatStringsSep "," vpnCfg.tunnelCidrs;
      };

      serviceConfig = {
        Type = "oneshot";
        RemainAfterExit = true;
        TimeoutStartSec = "60s";
        ExecStart = "${netnsUp}/bin/tgnotifbot-netns-up ${toString vpnCfg.configFile}";
        ExecStop = "${netnsDown}/bin/tgnotifbot-netns-down";
      };
    };
  };
}

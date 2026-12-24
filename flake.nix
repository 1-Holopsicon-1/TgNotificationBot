{
  description = "TgNotifBot — Telegram-бот расписания dmami (флейка с NixOS-модулем)";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];

      perSystem =
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        rec {
          packages = rec {
            tgnotifbot = pkgs.buildGoModule {
              pname = "tgnotifbot";
              version = "0.1.0";

              src = self;
              env.CGO_ENABLED = "0";
              vendorHash = "sha256-z/u6Y2GSEFOQFdcW8gMJq3KRn4Tdw2w8TVwY2YVv3Og=";

              # modernc.org/sqlite — pure-Go, CGO не нужен;
              # тесты гоняются в nix-сборке (hermetic, vendored-модули в окружении).
              doCheck = true;

              # go build из cmd/bot даёт bin/bot, а юниты ждут tgnotifbot.
              postInstall = ''
                mv $out/bin/bot $out/bin/tgnotifbot
              '';

              meta = {
                description = "TgNotifBot — Telegram notifications for dmami schedule";
                mainProgram = "tgnotifbot";
              };
            };
            default = packages.tgnotifbot;
          };

          checks = {
            tgnotifbot-sanitize = pkgs.runCommand "tgnotifbot-sanitize-test" { }
              ''
                export PATH=${pkgs.lib.makeBinPath (with pkgs; [ coreutils gawk gnugrep ])}:$PATH
                cp -r ${self}/deploy/vpn ./vpn
                chmod -R u+w ./vpn
                sh ./vpn/test-sanitize.sh
                touch $out
              '';
          };

          devShells = {
            default = pkgs.mkShell {
              buildInputs = with pkgs; [
                go
                gopls
                gotools
              ];
            };
          };
        };

      mapOutputs = key: nixpkgs.lib.genAttrs systems (system: (perSystem system).${key});
    in
    {
      packages = mapOutputs "packages";
      checks = mapOutputs "checks";
      devShells = mapOutputs "devShells";

      nixosModules.default = import ./nix/module.nix { inherit self; };
    };
}

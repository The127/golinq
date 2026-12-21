{
  description = "golinq development environment";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    git-hooks = {
      url = "github:cachix/git-hooks.nix";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    { nixpkgs, git-hooks, ... }:
    let
      systems = [
        "x86_64-linux"
        "aarch64-linux"
        "x86_64-darwin"
        "aarch64-darwin"
      ];
      forEachSystem = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});

      tools = pkgs: [
        pkgs.actionlint
        pkgs.cosign
        pkgs.gitleaks
        pkgs.go_1_27
        pkgs.golangci-lint
        pkgs.goreleaser
        pkgs.govulncheck
        pkgs.jq
        pkgs.just
        pkgs.reuse
        pkgs.syft
        pkgs.zensical
        (grant pkgs)
      ];

      grant =
        pkgs:
        let
          releases = {
            x86_64-linux = {
              platform = "linux_amd64";
              hash = "sha256-4CEj6pKGYR0Bul/y1xujQieZFAKsWqZo3B0fQFc4Jfc=";
            };
            aarch64-linux = {
              platform = "linux_arm64";
              hash = "sha256-zAhggkGNN1y3gU5RChj+1f5ZIWQnMJlZXGZyvKiVff0=";
            };
            x86_64-darwin = {
              platform = "darwin_amd64";
              hash = "sha256-jb5txIc0NYNDHsQih/NtJlL3I+DVXxpz9KVQyvBeZ5o=";
            };
            aarch64-darwin = {
              platform = "darwin_arm64";
              hash = "sha256-q/f8UhzwcrnYtBPiR8iFMExvsnUNJ0awIEu0wPyXMuc=";
            };
          };
          release = releases.${pkgs.stdenv.hostPlatform.system};
        in
        pkgs.stdenvNoCC.mkDerivation (finalAttrs: {
          pname = "grant";
          version = "0.7.1";
          src = pkgs.fetchurl {
            url = "https://github.com/anchore/grant/releases/download/v${finalAttrs.version}/grant_${finalAttrs.version}_${release.platform}.tar.gz";
            inherit (release) hash;
          };
          sourceRoot = ".";
          installPhase = ''
            install -D -m 755 grant $out/bin/grant
          '';
        });

      hook = pkgs: name: command: {
        enable = true;
        name = "just ${name}";
        entry = toString (
          pkgs.writeShellScript "just-${name}" ''
            export PATH=${pkgs.lib.makeBinPath (tools pkgs)}:$PATH
            ${command}
          ''
        );
        pass_filenames = false;
      };

      hooks =
        pkgs:
        git-hooks.lib.${pkgs.stdenv.hostPlatform.system}.run {
          src = ./.;
          hooks = {
            just-test = hook pkgs "test" "just test";
            lint = hook pkgs "lint" "just lint";
            arch = hook pkgs "arch" "just arch";
            reuse = {
              enable = true;
              name = "reuse lint";
              entry = "${pkgs.reuse}/bin/reuse lint";
              pass_filenames = false;
            };
            secrets = {
              enable = true;
              name = "gitleaks";
              entry = "${pkgs.gitleaks}/bin/gitleaks git --pre-commit --staged --redact --no-banner";
              pass_filenames = false;
            };
          };
        };
    in
    {
      devShells = forEachSystem (pkgs: {
        default = pkgs.mkShell {
          packages = tools pkgs;
          shellHook = (hooks pkgs).shellHook;
        };
      });

      formatter = forEachSystem (pkgs: pkgs.nixfmt);
    };
}

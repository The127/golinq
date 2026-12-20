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
        pkgs.gitleaks
        pkgs.go_1_27
        pkgs.golangci-lint
        pkgs.govulncheck
        pkgs.just
      ];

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

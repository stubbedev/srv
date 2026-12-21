{ self, ... }:
{
  perSystem =
    {
      inputs',
      lib,
      pkgs,
      self',
      ...
    }:
    let
      version = self.shortRev or self.dirtyShortRev or "dev";
    in
    {
      packages = {
        srv = (pkgs.buildGoModule.override { go = inputs'.devtools.packages.go; }) {
          pname = "srv";
          inherit version;
          src = lib.fileset.toSource {
            root = ../.;
            fileset = lib.fileset.difference (lib.fileset.gitTracked ../.) (
              lib.fileset.unions [
                ../flake.nix
                ../flake.lock
                ../nix
              ]
            );
          };

          # go-sum: df02fb5662634e1291b0f4eb82fd9fe1071e35e6e9c5798bf31f6bc723d92398
          vendorHash = "sha256-1xtDhYPpK2gIdnnsjAybgoxW+ji5Mi+6vnonahNKIuk=";

          # The build sandbox is isolated (no network, no sudo, no host
          # services), so the check phase may run the suite there
          # (internal/testsandbox).
          env.SRV_TEST_SANDBOX = "1";

          ldflags = [
            "-s"
            "-w"
            "-X main.Version=${version}"
            "-X main.Commit=${self.shortRev or self.dirtyShortRev or "dirty"}"
            "-X main.BuildDate=1970-01-01T00:00:00Z"
          ];

          meta = {
            description = "CLI tool for managing local development sites with Traefik reverse proxy";
            homepage = "https://github.com/stubbedev/srv";
            mainProgram = "srv";
          };
        };

        default = self'.packages.srv;
      };
    };
}

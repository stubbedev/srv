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

          # go-sum: 84a30835fa2fd58d53f87bfc7c4bf22c9b2adbaaa85eb38f7ddb3aaad36e6765
          vendorHash = "sha256-6DbCMrBwWR8xA3Mr+ptKnTO/A2itnh/K9gB7X8qPnaE=";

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

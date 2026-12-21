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

          # go-sum: 1a3138bfb872ea09bc40edb67bfa5bbecf87b88397e5f2781eec969cf3c9c0f1
          vendorHash = "sha256-fqcmi6CkMhk7+rdn9oSePVKrL5MDOhllHqZd1+PEu7s=";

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

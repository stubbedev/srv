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

          # go-sum: d85d76d582b1abeba98f5ba72c1021736cec042cff488c53cff95740d594fde7
          vendorHash = "sha256-cnHYTDcjkd8tp+N2OmwaTGNjYvncP8rPS2UU7SIUUOE=";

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

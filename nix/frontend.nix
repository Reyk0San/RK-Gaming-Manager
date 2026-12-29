# nix/frontend.nix
#
# Hash update: when package-lock.json changes, regenerate npmDepsHash with:
#   nix run nixpkgs#prefetch-npm-deps -- ui/frontend/package-lock.json
{ buildNpmPackage, lib, src, stdenv, version }:

buildNpmPackage {
  pname = "nexorious-frontend";
  inherit version;
  nodejs = import ./nodejs-24.nix stdenv.hostPlatform.system;

  # src is the flake root (self); we reference the frontend subdirectory.
  src = "${src}/ui/frontend";

  npmDepsHash = "sha256-1hMqHX1JyIQjKnzlfu92DpMYb/iXGRfVa4IhZ1vGypQ=";

  installPhase = ''
    runHook preInstall
    cp -r dist $out
    runHook postInstall
  '';

  meta = {
    description = "Nexorious frontend assets (React SPA)";
    license = lib.licenses.mit;
  };
}

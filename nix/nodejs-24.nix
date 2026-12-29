system:
let
  source = builtins.fetchTarball {
    url = "https://codeload.github.com/NixOS/nixpkgs/tar.gz/6219c6f4097c3e4f89f0e329a5b924b83164e3bd";
    sha256 = "sha256-I5otyhpWt6SyvkYt504xjJdhOGS8XjN4OHb3eY0TI5w=";
  };
  node = (import source { inherit system; config = { }; overlays = [ ]; }).nodejs_24;
in
assert node.version == "24.24.0";
node

{
  pkgs ? let
    lock = builtins.fromJSON (builtins.readFile ./flake.lock);
  in import (builtins.fetchTree lock.nodes.nixpkgs.locked) { },
}:

pkgs.mkShell {
  packages = [ pkgs.go pkgs.opentofu pkgs.oci-cli pkgs.python3 ];
}

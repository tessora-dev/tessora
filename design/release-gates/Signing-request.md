# Public fixture keys requested from the Tessora specification issuer

For the v0.6.1 Consolidated Edition (specification 0.6.0), please check the 23 bindings below against the public verification keys held in your own signing records. The list comes from the distributed fixtures. It cannot establish their origin. Report any disagreement, missing record or revoked key. Do not reconstruct a trust file from this distribution.

## What to return

1. A JSON array of public JWKs from the independent registry. Provide each listed `kid` once, with its exact `typ`, `alg` of `EdDSA`, `kty` of `OKP`, `crv` of `Ed25519` and the unpadded base64url public value `x`. Include `use` only where indicated. A dash means omit that field. Include no private key fields, credentials or production keys.
2. The lower-case SHA-256 of the exact file bytes, including any trailing newline, through a separately authenticated channel. On the issuer's machine, `shasum -a 256 keys.json` computes that value. Confirm the digest applies to this edition and these fixture purposes.

The last column below is the SHA-256 of one public JWK in JSON Canonicalization Scheme form, including its purpose. The requested file digest covers the entire array as sent. The parent column reports whether the same binding was present in the separately pinned v0.5.5 archive. All rows need independent verification.

| Key ID | Purpose | use | Parent | JWK SHA-256 |
|---|---|---|---|---|
| admission-test-55 | tessora-admission-v1 | - | yes | 0dce18fffc48f82db61e7187af5954bf9beb6caf2ca203a34a5adcdad6230b3c |
| bridge55 | tessora-bridge-v1 | - | yes | 969adf51cbc970bd5079ca547930a552cd4137c282a0069d3ad7dd1d8fd89165 |
| bundle60 | tessora-bundle-v1 | - | no | 0a366d307a7250a0cca6380de3e853b39c36b35abde8bff32042dafa8a0227e7 |
| demo-assertion | tessora-assertion-v1 | - | yes | 427969100999d2b66e6b3ede3b9dd8b07e9997f3a82a7543d024d1a7dd9d7442 |
| demo-release-r2 | tessora-release-v1 | - | yes | e658eceb09ac54b2d950535c81c3158ac335a651e01643f4f615319e9d42a1d7 |
| demo-vote-receipt | tessora-vote-receipt-v1 | - | yes | 700eee0703a877ef4bd9ab09b74d851030002bde950b723fccd17a23cd8b5d67 |
| fixture | release | sig | yes | 4be380db009ab0d695724f2a057c6bcbc5c4b40f2ac02d6f54e7e57c14b5e5c9 |
| host-test | tessora-host-v1 | - | yes | f5a71dcd5e9832ea1933eb27b54ae0d366925fbed410bef7e331a4d04cc30475 |
| host60 | tessora-host-v1 | - | no | d593b666036baef72d55b459e026e931d6be92f8c3e88f45087e71f6faeee77e |
| issuer1 | tessora-bridge-v1 | - | yes | 26742e08f3fe6cbe47017a9334172e2f1b01e78e27cacab339a3e15bfd191e9c |
| registry-test | tessora-bundle-v1 | - | yes | a8a03a3be3d220273608c97d9c8a41d4043769e6e20ff4710746171a92d0aca7 |
| release60 | tessora-release-v1 | - | no | ab2a4d9518fd4d28ca5335d4af056d9507ea28e919e7f743be3e99f5404998d9 |
| research60 | tessora-admission-v1 | - | no | 9397bfb9cae7e1ae816436edf5d3fdc6ada94213332902cdb18d41128e30546e |
| test-approval | approval | sig | yes | 8e80eb6639be6d8802dc0b609969b5c1255b1dc15c47fe19cebe4b6a4cf8085e |
| test-assertion | assertion | sig | yes | 75bc7ccc43bb972dda66973de87ff882000594f7a12ccf952946b4cf0016cb7d |
| test-extension | extension | sig | yes | 73a154dd4f9d067e06f96f7b86eed59041c418fba52233def3ff49d22ea9dd5b |
| test-result | result | sig | yes | dfbf5c305667fa224cedb2969c16b6112768077474b8f978fad9786ada727504 |
| test-runtime-manifest | runtime-manifest | sig | yes | eb3b731e7ace704bd943e00800f86feeb81f1894823960b0b2e8f7bf0dbfef0d |
| test-runtime-reply | runtime-reply | sig | yes | 11b2d1c9c413c7e6e7393ce8b2b6c72e424159a84da41c276c9c1f698a2888ce |
| test-runtime-rpc | runtime-rpc | sig | yes | cb766db5bcad4689b0f0c1720132273de4949ee1abaa0220d02735e8ba46a774 |
| test-task-grant | task-grant | sig | yes | 91240e3c4863affcae47a9b656fd8c34e1382214908a4a07be836990bc614499 |
| test-worker-set | worker-set | sig | yes | 4ca27f7ec0964a41d4c3af8679a58252dba6824709f3e2a46713614a24de6a3b |
| tick55 | tessora-admission-v1 | - | yes | b228a510a84713a47931987c4ccb69d2e11c12057aa731204604b50d48caec69 |

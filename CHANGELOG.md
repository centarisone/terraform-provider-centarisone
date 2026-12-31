# Changelog

## [0.4.0](https://github.com/centarisone/terraform-provider-centarisone/compare/v0.3.0...v0.4.0) (2026-12-31)


### ⚠ BREAKING CHANGES

* centarisone_project needs a CentarisOne that has email_password_enabled. No released CentarisOne has it yet.

### Features

* choose whether a project offers a password at email sign-in ([1a8d16c](https://github.com/centarisone/terraform-provider-centarisone/commit/1a8d16c7893f33aaa8a30ee1f09172afbb1f1373))


### Bug Fixes

* correct the texts about mail through Platform and the sender name ([1a8d16c](https://github.com/centarisone/terraform-provider-centarisone/commit/1a8d16c7893f33aaa8a30ee1f09172afbb1f1373))
* say when CentarisOne is too old for a project ([1a8d16c](https://github.com/centarisone/terraform-provider-centarisone/commit/1a8d16c7893f33aaa8a30ee1f09172afbb1f1373))

## [0.3.0](https://github.com/centarisone/terraform-provider-centarisone/compare/v0.2.0...v0.3.0) (2026-12-31)


### Features

* manage the Google client of a project ([6bf1625](https://github.com/centarisone/terraform-provider-centarisone/commit/6bf1625a2b360fce84377c4a71e899c8a1c149e2))
* manage the groups of an organization ([6bf1625](https://github.com/centarisone/terraform-provider-centarisone/commit/6bf1625a2b360fce84377c4a71e899c8a1c149e2))
* manage the mail server of a project and its mail through Platform ([6bf1625](https://github.com/centarisone/terraform-provider-centarisone/commit/6bf1625a2b360fce84377c4a71e899c8a1c149e2))
* manage the permissions and roles of a project ([6bf1625](https://github.com/centarisone/terraform-provider-centarisone/commit/6bf1625a2b360fce84377c4a71e899c8a1c149e2))
* manage the policies of a project ([6bf1625](https://github.com/centarisone/terraform-provider-centarisone/commit/6bf1625a2b360fce84377c4a71e899c8a1c149e2))
* set the sender name and address of an application ([6bf1625](https://github.com/centarisone/terraform-provider-centarisone/commit/6bf1625a2b360fce84377c4a71e899c8a1c149e2))


### Bug Fixes

* hide more forms of a secret in an error ([6bf1625](https://github.com/centarisone/terraform-provider-centarisone/commit/6bf1625a2b360fce84377c4a71e899c8a1c149e2))

## [0.2.0](https://github.com/centarisone/terraform-provider-centarisone/compare/v0.1.0...v0.2.0) (2026-12-30)


### ⚠ BREAKING CHANGES

* the data source centarisone_organization has no home_project_number any more. Remove it from your configuration. An organization slug must be unique on the whole server.
* remove API key support and the Go SDK dependency
* `kind` refuses `product` and `iac`.

### Features

* add the centarisone_project_domain resource ([6afe51d](https://github.com/centarisone/terraform-provider-centarisone/commit/6afe51d0885a62d80009bb04e7198b4c88cfcf16))
* extract CentarisOne Terraform provider from cns-terraform ([7cdeaaa](https://github.com/centarisone/terraform-provider-centarisone/commit/7cdeaaabfbe6469e690d09fa59bfbec69d17d37d))
* find an organization by its slug alone ([8f62c08](https://github.com/centarisone/terraform-provider-centarisone/commit/8f62c087209681a17b5f9ad2a7615b315238dd5d))
* retry requests safely and manage the logout address of an application ([c3d8590](https://github.com/centarisone/terraform-provider-centarisone/commit/c3d85905cd93639680d1a913358597c984eccfe6))
* show the error of CentarisOne without secrets ([91ac579](https://github.com/centarisone/terraform-provider-centarisone/commit/91ac5792c827c713ac365ccdab63e613dcb3df79))
* wire the provider to the local CentarisOne Go SDK ([6675007](https://github.com/centarisone/terraform-provider-centarisone/commit/6675007c479b2509447644145d937676acfe60be))


### Bug Fixes

* hide more forms of a secret, clean server text and form-encode the credentials ([358dd17](https://github.com/centarisone/terraform-provider-centarisone/commit/358dd17d748d1ea848646d207ec3ca97ed127117))
* refuse a UUID as a slug ([4969383](https://github.com/centarisone/terraform-provider-centarisone/commit/4969383d8b97c6475d2c3cee41f0417531d20875))
* refuse a wrong sign-in domain before the old one is removed ([276cfba](https://github.com/centarisone/terraform-provider-centarisone/commit/276cfba5792bc3ca7812be6505f9e1eb20dc5bb4))
* say what a retry can do, and test the paths the review found open ([383fbe7](https://github.com/centarisone/terraform-provider-centarisone/commit/383fbe7f26d4758286841a187a07fe6340076f15))
* use the numbers and slugs of the current admin API ([719a662](https://github.com/centarisone/terraform-provider-centarisone/commit/719a662bf8253f8d2ad1df1a5ec7440a598a41a4))


### Code Refactoring

* remove API key support and the Go SDK dependency ([0ed2342](https://github.com/centarisone/terraform-provider-centarisone/commit/0ed23428c43603695c74f5a92c467707f073b3ca))
* use the new service account kinds ([0bba7bd](https://github.com/centarisone/terraform-provider-centarisone/commit/0bba7bd5e2750bec3f1559fcfab389b9776a3989))

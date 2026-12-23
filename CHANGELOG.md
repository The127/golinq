# Changelog

## [0.5.0](https://github.com/The127/golinq/compare/v0.4.0...v0.5.0) (2026-12-23)


### Features

* order the changes of a save by foreign keys and unique indexes ([d60f933](https://github.com/The127/golinq/commit/d60f9337176087639a2e26754f961aa676052295))
* raise the version of a row that a save doesn't change with RaiseVersion ([345891b](https://github.com/The127/golinq/commit/345891b931b97ed654eb19f815a6c99184d3db1c))
* support rqlite ([8427009](https://github.com/The127/golinq/commit/842700953e738e734b3a5f580639c6607a20f58d))


### Bug Fixes

* raise the version in Upsert and ExecuteUpdate ([d65ca61](https://github.com/The127/golinq/commit/d65ca610d3b8d4dc257b71d4da7629f7aca9d591))
* report an empty branch of a lambda instead of panicking ([3f4f3ba](https://github.com/The127/golinq/commit/3f4f3ba2d54ade6ceea2edfd5bc159bc186d571f))
* save the new parent of a row that has other changes too ([328c8bd](https://github.com/The127/golinq/commit/328c8bdf72c8ed627ea9b9dd1291c16fb3749390))

## [0.4.0](https://github.com/The127/golinq/compare/v0.3.0...v0.4.0) (2026-12-22)


### Features

* queue Upsert and InsertIgnore in a Session ([e472873](https://github.com/The127/golinq/commit/e472873c63b256b49392d4a33a5be3ce89f0537f))

## [0.3.0](https://github.com/The127/golinq/compare/v0.2.0...v0.3.0) (2026-12-22)


### Features

* add Single, Last and All to queries and sets ([80a117e](https://github.com/The127/golinq/commit/80a117ed1477d39c50a07ea65d342d80b1b512da))
* combine queries with Union, Concat, Intersect and Except ([f918d9c](https://github.com/The127/golinq/commit/f918d9c72cc6351dc74c26b38d7697b34bdf963e))
* compare a time in a lambda with After, Before and Equal ([5ef63f7](https://github.com/The127/golinq/commit/5ef63f774c1f96edf48c1ba923a6e2a4f9ceedff))
* convert numbers and negate a value in a lambda ([7b61cd7](https://github.com/The127/golinq/commit/7b61cd7c50504a3cd66415db1256bb8610cbb139))
* count the length of a text in a lambda ([0119d89](https://github.com/The127/golinq/commit/0119d89caa064fadb04603e9f7801086392bd186))
* insert a row or change the row it clashes with with Upsert ([2acba1c](https://github.com/The127/golinq/commit/2acba1cf605290aa75a2e74276def50d991d4eec))
* let a subquery ignore the query filter of its entity ([8f5d54b](https://github.com/The127/golinq/commit/8f5d54b70d39d7f0374eeb07a356025da9910b68))
* lock rows with ForUpdate, ForShare, NoWait and SkipLocked ([2e1b763](https://github.com/The127/golinq/commit/2e1b7635142341d98951925007795d5ac390331c))
* pass the name of a function where a lambda goes ([e3f92ea](https://github.com/The127/golinq/commit/e3f92ea1faeb8696a594d66320bd99eccf72060e))
* read a window frame by value or by group with Range and Groups ([59be98a](https://github.com/The127/golinq/commit/59be98a2e206e3aee09c7e75cd21269fdbcb6a30))
* read the first row of an ordered subquery ([8bcb841](https://github.com/The127/golinq/commit/8bcb841780a5726c7ceb67084ac653e8ef163f0f))
* read the parts of a time in a lambda ([9a1349f](https://github.com/The127/golinq/commit/9a1349fe7c2a07dd06151951781326b2f7d1674b))
* read the value of a pointer field with * in a lambda ([7d9a10f](https://github.com/The127/golinq/commit/7d9a10fce6175956df967cd9d28f67718d5d416f))
* replace text and take the absolute value in a lambda ([f079a25](https://github.com/The127/golinq/commit/f079a25a9602995743f7ac8af398225db487fddb))
* set a JSON field with ExecuteUpdate ([a2a0468](https://github.com/The127/golinq/commit/a2a0468fed4c1e5fd4547ecc0820d74cef34c64b))
* sort and page the rows of a subquery ([3885d85](https://github.com/The127/golinq/commit/3885d85b57499761a8017737af86f58b65cd5ae9))
* use if and switch in a lambda ([1b892c9](https://github.com/The127/golinq/commit/1b892c958bc057fc86d4c252e544e8b197ac71d4))
* use xmin as the version of a row on PostgreSQL ([e863083](https://github.com/The127/golinq/commit/e863083bb7f0dbb4bdb0ed5978d87b3ebfd62b89))


### Bug Fixes

* build the migration tool without the drivers of other databases ([c37b330](https://github.com/The127/golinq/commit/c37b33016ab495053ff70403b14c7f7ac899a85e))
* escape the wildcards of a column in Contains, HasPrefix and HasSuffix ([38f92dd](https://github.com/The127/golinq/commit/38f92dd2bc8236d4dae6cfc8cba423050c3f5c14))
* keep the fraction of an average on MySQL ([847d07d](https://github.com/The127/golinq/commit/847d07d2fd2bead6ac3044ee69af49ae8d962bec))
* refuse a row lock inside a set operation ([0b86f49](https://github.com/The127/golinq/commit/0b86f497c240a96c4893949998e6b72f0848a796))

## [0.2.0](https://github.com/The127/golinq/compare/v0.1.0...v0.2.0) (2026-12-21)


### Features

* store hstore columns on PostgreSQL ([f1ab632](https://github.com/The127/golinq/commit/f1ab6320dde08ec2683998c49820319ad0bfcc12))


### Bug Fixes

* copy a map when a session remembers a field ([ffe3e1c](https://github.com/The127/golinq/commit/ffe3e1ccefcefea7cf64c3045d7bbee58ef25bb9))

## 0.1.0 (2026-12-21)


### ⚠ BREAKING CHANGES

* name the module github.com/The127/golinq
* **linq:** let a query go on after Select
* **linq:** make Include return the pointers that the Session tracks

### Features

* **linq:** add a Session with change tracking and optimistic concurrency ([e6c671d](https://github.com/The127/golinq/commit/e6c671dc0d47a550a532020dd576c877c8bc0bbb))
* **linq:** add alternate keys ([1b63b63](https://github.com/The127/golinq/commit/1b63b639a2d548cc29baea239ed2d4d15841aafb))
* **linq:** add bulk updates and deletes, and your own SQL ([7e16569](https://github.com/The127/golinq/commit/7e16569f5d20671afd194afc4ff2773611786c4c))
* **linq:** add ILike, a Like that ignores the case on every database ([e56acd9](https://github.com/The127/golinq/commit/e56acd95b2a1d517a1fedf767722d92bd755cb62))
* **linq:** add Like, and functions that only some databases have ([d55292e](https://github.com/The127/golinq/commit/d55292e130477793576ea809007b5c0588562ce1))
* **linq:** add query filters ([fae9c37](https://github.com/The127/golinq/commit/fae9c3756531f8a44b91d613f77f726c383bd32e))
* **linq:** add transactions across several saves ([bbd288f](https://github.com/The127/golinq/commit/bbd288f60d0b8806a7f5880a2d541d3094456b7b))
* **linq:** add triggers for one entity type ([3231441](https://github.com/The127/golinq/commit/32314411ecacab93f96968194a3ddabfb57e6d59))
* **linq:** add window functions ([4f8b724](https://github.com/The127/golinq/commit/4f8b724838026a24d1f273518551b6c52060dd08))
* **linq:** choose the names of tables and columns with a naming strategy ([afcf243](https://github.com/The127/golinq/commit/afcf24336cad085493e740a78f5d9a3f1effd0fa))
* **linq:** finish transactions with options and session rollback ([f6a120f](https://github.com/The127/golinq/commit/f6a120fc8489898efbd81dc8a2835b4ea2d7badd))
* **linq:** give a column a default, and let the session use it ([c438a94](https://github.com/The127/golinq/commit/c438a948d51a14de4c6f73c36ab97ae8175d1695))
* **linq:** give indexes a name, a method and the options of the databases ([336eed8](https://github.com/The127/golinq/commit/336eed8646b9140123504532b8437ac60172d9dc))
* **linq:** give Set the other methods of Query ([167243a](https://github.com/The127/golinq/commit/167243ac782e88f8f4555478d6edf4084045c02e))
* **linq:** go on after a Select of a single value ([ba25dfa](https://github.com/The127/golinq/commit/ba25dfa08e5fda3f9def51c33e7f6e452a9955a8))
* **linq:** hook into SaveChanges with interceptors ([23c9e3a](https://github.com/The127/golinq/commit/23c9e3a3646ee178ace56af5ff625f16eff9dd4c))
* **linq:** join a query that went on after Select ([6449981](https://github.com/The127/golinq/commit/644998148d63f41706c0df83f86e3bb52cd95700))
* **linq:** let a query go on after Select ([0ad9ce9](https://github.com/The127/golinq/commit/0ad9ce9a2ce8b0a9a728fe69c2eb653e49f5989d))
* **linq:** make Include return the pointers that the Session tracks ([f5aac1f](https://github.com/The127/golinq/commit/f5aac1f35cbd9d74da6ea7d0a9d7533d9e9117df))
* **linq:** make the foreign keys follow the navigation properties ([d77e35e](https://github.com/The127/golinq/commit/d77e35e8b9a7e3a22a4bdc2f9cc2b7045dbe5a3c))
* **linq:** mark an integer field as the version of a row ([6b17118](https://github.com/The127/golinq/commit/6b17118e29053df104d5413632785dc4abc05a89))
* **linq:** name foreign keys and primary keys, and choose the names by convention ([729509b](https://github.com/The127/golinq/commit/729509b00b4d859ede7225ad096de14afab48313))
* **linq:** read inside a JSON field in a query ([0e3d891](https://github.com/The127/golinq/commit/0e3d891efb84732c73d82844d77b007bb97424e1))
* **linq:** read through the session, like a DbSet ([a49e0c8](https://github.com/The127/golinq/commit/a49e0c8b465f551fac72cbda1bd44689e39f81fd))
* **linq:** store a struct, map or slice as JSON ([823d455](https://github.com/The127/golinq/commit/823d45573f83e855900c9ada773320db7a83cd72))
* **linq:** support UUID columns and keys ([fe36bbc](https://github.com/The127/golinq/commit/fe36bbcbe47e00c0b486c9ba8abab8bb7ad5e14d))
* **linq:** turn the errors of the database into errors you can test for ([926dbd5](https://github.com/The127/golinq/commit/926dbd514cae8bc85c59d15f5624ce8287d4b4e6))
* **postgres:** classify the errors of lib/pq ([7b82aa3](https://github.com/The127/golinq/commit/7b82aa3cb6108e8042073c36944cb200749b31b7))
* **sqlite:** add a dialect for SQLite ([c2a0a8a](https://github.com/The127/golinq/commit/c2a0a8af703bc3f4bdb36ade5a6a94fb43cffecc))


### Bug Fixes

* **golinq:** let golinq overlay write into a directory that exists ([a35c573](https://github.com/The127/golinq/commit/a35c573e0ff46e5fcc03860ae24c04697c0981de))
* **golinq:** let the mutation test run with the precompiled sources ([fee59f8](https://github.com/The127/golinq/commit/fee59f874844ada09af80e84442e08bb91a6ce4d))
* **golinq:** make the cover tool read the precompiled sources ([e2a8666](https://github.com/The127/golinq/commit/e2a86665ef2231639197b63a21c4a0e3312280f9))
* **golinq:** use real paths in the mutate worktree ([f404fe2](https://github.com/The127/golinq/commit/f404fe274969f43f16630c644089fca4e19e425a))
* **linq:** apply query filters to a ManyToOne that a lambda follows ([6fa29b3](https://github.com/The127/golinq/commit/6fa29b3c344af2fb6ef2966d238f9575c986db8a))
* **linq:** refuse to add an entity with an empty key it can't generate ([a8d5efb](https://github.com/The127/golinq/commit/a8d5efb6fb1b3799f74de01407040d028376b7bc))


### Code Refactoring

* name the module github.com/The127/golinq ([5a605b0](https://github.com/The127/golinq/commit/5a605b0ce7420c4b8355494027e156cfcafec844))

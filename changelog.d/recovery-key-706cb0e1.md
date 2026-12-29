### Changed
- New TPM-only installs use a 32-letter lowercase recovery key. The graphical and terminal installers show four groups of eight and wait for you to save the key before formatting the encrypted partition. At boot, type the key in lowercase, without spaces. Existing installs keep their keys.
- Headless installs still print the ungrouped recovery key on stderr, and `--json-progress` still sends it in `recovery_key.key` on stdout without waiting for confirmation. Update any automation that expects 64 hexadecimal characters and save the value as emitted.

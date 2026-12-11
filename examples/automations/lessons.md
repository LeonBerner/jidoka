---
# The weekly lessons pass. Copy this file into factory/automations/ and set
# repo to the repository that holds your config.yaml and factory/. It must be a
# project Jidoka works on. See docs/factory.md, "Lessons from corrections".
schedule: "0 6 * * 1"
timezone: UTC
repo: acme/jidoka-config
pipeline: lessons
---
Learn from the corrections people made on merged jobs since the last pass.

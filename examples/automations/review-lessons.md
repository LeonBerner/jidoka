---
# Lessons from review comments, each month. Copy this file into
# factory/automations/ and set repo to the repository that holds your factory/.
# It must be a project Jidoka works on. See docs/lessons.md.
schedule: "0 6 1 * *"
timezone: UTC
repo: acme/jidoka-config
pipeline: review-lessons
vars:
  repositories: acme/web acme/api
---
Learn from what people asked for more than once in review.

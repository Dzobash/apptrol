---
name: leaving-pr-comments
description: Format and check comments that an agent writes on GitHub for the owner. Use before posting any PR or issue comment, review reply, or dismissal reason.
---

# Leaving PR Comments

Posting is public and needs the owner's OK. Show the final text first. One OK can cover several replies if the owner says so. Only the coordinator posts.

Start every comment with this note:

```markdown
> [!NOTE]
> 🤖 **<model> responding on behalf of <GitHub login>**

The comment starts here.
```

- Use the model name from the tool or the model catalog, and never guess it. If no model name is known, use the tool's name.
- Use the owner's GitHub login, never a real name or email address.
- Put the note only at the top, with no second signature. Do not use it in PR descriptions, commit messages, or text the owner wrote word for word.

Write directly:

- Start with the conclusion.
- Point to the code, check, or reproduction that proves it.
- Separate what you checked from what you think.
- Leave out thanks, filler, and progress reports.

Before posting, check the whole text, quotes and attachments included, for secrets and private data. Never describe a security flaw in a comment. Afterwards, confirm that GitHub returned the comment's link. Resolve a review thread only after its answer is posted.

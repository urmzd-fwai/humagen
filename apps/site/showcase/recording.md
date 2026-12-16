# Shift Lead recording

The film uses the Humagen console and humagenctl from cc043838b, version 0.306.1.
It joins three Chrome captures in one local development workspace. The recorder typed and clicked in the real UI.
We removed navigation and adjusted pauses. This is a selected example, not a timing or reliability test.

## Setup

Use an isolated, loopback-only workspace with development sign-in and memory storage.
We configured the entry agent’s model before filming. The new agent inherited local / apple-on-device.
This is a local alias. A custom OpenAI-compatible adapter on loopback passed the system and user text
to Apple Foundation Models on macOS through LanguageModelSession.streamResponse and SystemLanguageModel.default.
It forwarded incremental text as server-sent events. Apple does not expose the precise weights revision here.
The adapter requires separate setup. A compatible streaming text provider can also run the example.

## Repeat the example

1. Open Agents, choose New Agent, start from scratch and name it Shift Lead. Select Inspector and create it.
2. In Settings, open Instructions. Save the following as revision 2.

> Turn shift notes into a checklist. List only open tasks with the owner and deadline. If nobody is assigned, write Unassigned. Skip completed work. Return only the checklist.

3. Return to Shift Lead and send these synthetic notes.

> Leo will count boxes by 2 pm. Nobody has claimed the noon freezer check. Mia will call the supplier by 10 am.

4. Check the reply against the notes. This take retained Leo and Mia and marked the noon freezer check unassigned.
   The saved text matched the adapter’s four streamed chunks by SHA-256.
   Earlier trials with different notes retained completed work or inferred the wrong owner.
   This take does not test completed work. Review results before acting.

The agent generated text. It used no tools, sent no notification and changed no assignments.
The operator created the agent and saved the revision. The film does not demonstrate an approval or autonomous learning.

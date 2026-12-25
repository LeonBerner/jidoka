# Prototype of the Tsune redesign

The playbook and the mocks for the new name and the new look, with sample data. The owner chose this
direction on 25 December 2026. It replaces the [Ledger prototype](../ledger-redesign/README.md). It is a
reference for [#913](https://github.com/LeonBerner/tsune/issues/913) and its parts, and not product code.

## Open it

Open `playbook.html` in a browser. It needs no build and no server. It loads its fonts from Google Fonts,
so it shows other fonts when you are offline. It has the rules for the name, the fox, the logo, the colours,
the type, the app, the text and the landing page.

The files in `mocks/` do not run in a browser alone. They are the source of a design canvas of the owner,
and they load `support.js`, which is not here. Read them for the layout, the values and the texts. The
owner can show the version that you can click.

## Files

| File | What it has |
| --- | --- |
| `playbook.html` | The rules, with the logo and the four states of Kit |
| `img/review.webp`, `img/review-phone.webp` | A job that needs a person |
| `img/stopped.webp`, `img/stopped-phone.webp` | A stopped job |
| `img/landing-new.jpg`, `img/landing-new-phone.jpg` | The full landing page |
| `img/landing.webp`, `img/landing-phone.webp` | The top of the first landing page, which the new one replaces |
| `mocks/App.dc.html` | The web app: the list, Review, Files, Log, Details, New job and the setup pages |
| `mocks/AppLog.dc.html`, `mocks/AppDark.dc.html`, `mocks/AppNew.dc.html`, `mocks/AppPipelines.dc.html` | One state of the web app each |
| `mocks/AppPhoneList.dc.html`, `mocks/AppPhoneJob.dc.html` | The web app on a phone |
| `mocks/LandingNew.dc.html`, `mocks/LandingNewPhone.dc.html` | The landing page |
| `mocks/Landing.dc.html`, `mocks/LandingPhone.dc.html` | The first landing page. The new one replaces it |
| `mocks/Prototype.dc.html`, `mocks/PrototypeWide.dc.html` | The first landing page and the web app together |
| `mocks/Kit.dc.html`, `mocks/Track.dc.html`, `mocks/JobRow.dc.html`, `mocks/Button.dc.html`, `mocks/Composer.dc.html` | The shared parts |

## The landing page

The owner chose a new landing page on 26 December 2026. It replaces the section "Landing page" of the
playbook, and also the rules of the playbook for the gradient and for "Meet Tsune".
[#793](https://github.com/LeonBerner/tsune/issues/793) has the order of the page, and
[#784](https://github.com/LeonBerner/tsune/issues/784) has the new rules.

The page shows two things that the product does not have yet:

- The terminal panel shows `tsune watch`, and says that Rex shows which job needs a person. Both need
  [#919](https://github.com/LeonBerner/tsune/issues/919).
- One panel shows that a person holds **Merge**. That needs
  [#785](https://github.com/LeonBerner/tsune/issues/785).

The picture of the app at the top still has the button that needs one press.

## Decisions after the mocks

The owner decided these points later, so the mocks do not show them:

- A person holds **Merge** and **Approve** for 800 ms. The mocks need one press.
- The rating of the merge gate is closed at first. The mocks show it.
- A message to a running agent has the label "Note for the next run". The mocks say that the agent acts on it.

## Limits

- When a mock and an issue differ, the issue is right.
- The product cannot do everything that the mocks show. For example, no step writes the notes that Review
  shows.
- The install command in the mocks is a placeholder.

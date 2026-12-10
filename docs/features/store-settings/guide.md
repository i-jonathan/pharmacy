# Store settings: staff guide

## What it's for

Store settings hold the details of the shop running the app: its name, address and phone, and the line printed at the bottom of receipts. They brand the app as your own: the name shows on every screen, the sign-in page and every printed slip. Admins change them.

## Who can use it

| Role | Can do |
|---|---|
| Admin | Change the store name, address, phone and receipt footer |
| Everyone else | Sees the name and details on screens and slips, but can't change them |

## Where to find it

In the sidebar, open **Administration**, then choose **Store**.

## Tasks

### Change the store details

1. Open **Administration** and choose **Store**.
2. Under **Store details**, fill in or change **Store name**, **Address** and **Phone**. Under **Receipt**, fill in or change **Receipt footer**. The **Receipt preview** on the right shows how the top and bottom of a receipt will look.
3. Press **Save**. To go back to what was saved before, press **Undo changes** instead.

**You'll see:** "Saved. Other open screens show the change when they next load a page." The name at the top of the sidebar changes straight away on your screen.

## What happens next

- The store name shows in the sidebar, on the sign-in page, in the browser tab and on the "page not found" and error pages.
- Receipts print the name, each line of the address, and "Tel:" with the phone at the top, and the footer lines at the bottom. Reprinted receipts from Sales History use the details as they are now.
- Health check slips print the same name, address and phone at the top.
- Other people's open screens, such as a till already open, keep the old details until the page is reloaded (moving between pages inside the app doesn't do it). Reload open tills after a change, or their receipts keep the old details.

## Rules and limits

- The store name is needed and can be up to 80 characters, on one line, with at least one visible character.
- The address can be up to 200 characters over at most 3 lines. Blank lines are left out. Leave it empty to print no address.
- The phone can be up to 40 characters on one line, for example two numbers separated by a slash.
- The receipt footer can be up to 200 characters over at most 3 lines, for example a thank-you or your returns policy. Leave it empty to print no footer.
- Every change is recorded with who made it and what it was before.

## When something goes wrong

| You see | What it means | What to do |
|---|---|---|
| "Someone else saved the store details while you were editing. The form now shows their changes with yours: press Save to keep yours too." | Another admin saved while you were editing. The boxes you didn't touch now show their changes; yours are kept. | Press **Save**. |
| "... and also changed the phone (or another box). The form shows their other changes with yours: Save keeps yours, Undo changes shows all of theirs." | You and the other admin changed the same box. | Decide which to keep: **Save** keeps yours, **Undo changes** shows theirs. |
| "... and theirs couldn't be loaded. Reload the page, then make your changes again." | The connection dropped while fetching their changes. | Reload the page and make your change again. |
| "Enter the store name." | The name box is empty. | Type the shop's name. |
| "The address is too long: keep it to 200 characters." (or the name, phone or footer), "... can have at most 3 lines." or "... must be on one line." | A box has more than a receipt can carry. | Shorten it. |
| "... has a character that can't be printed." | Something pasted in carried a hidden character. | Clear the box and type the text again. |
| "Could not reach the server. Check the connection and save again." | The connection dropped, so the save may or may not have gone through. | Press **Save** again. If it had gone through, you'll see a "Someone else saved" message; press **Save** once more. |

## Questions people ask

**Why does the till still show the old name?** It loaded before the change. Reload the page in the browser to pick up the new one.

**Can I add a logo or choose the colours?** Not yet; both are planned, as are more receipt options.

## Related

- [Health checks](../health-checks/guide.md): the slip header uses these details.

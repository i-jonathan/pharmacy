# Purchase orders: staff guide

## What it's for

Purchase orders are how the shop plans what to reorder. An order is built from customer requests, items running low, or simply what the shop decides it needs. Once it's agreed, it's exported as a PDF and sent to the supplier, mostly on WhatsApp. When the delivery comes, it's received against the order, so you can see what has arrived and what is still outstanding.

## Who can use it

| Role | Can do |
|---|---|
| Cashier | Start an order, edit any draft (their own or a colleague's), submit any draft for approval, pull a submitted order back to a draft, choose a related order when receiving items. Sees everyone's orders, so nobody writes the same order twice. |
| Manager, Admin | Everything a cashier can, plus: edit any draft or open order, approve or reject, export the PDF to send, receive deliveries against an order, close an order, pull an approved order that has received nothing back to a draft, merge two orders, and move what's still outstanding to another supplier. Sees everyone's orders. |

Anyone without either permission sees "You do not have permission to use purchase orders. Ask an administrator for access."

## Where to find it

- **Sidebar → Inventory → Purchase Orders.** Managers see a small number next to it when orders are waiting for their approval.
- **Dashboard:** managers see a banner, "*N* purchase orders waiting for your approval", that opens the approval list.
- **Low Stock page → Create purchase order** starts a new order with the low stock list already open.

## How the shop uses it

Every week, sometimes several times a week, a cashier starts an order from what's needed, what's in stock, what's already on order, and any customer requests. The manager then checks it: adds or changes quantities, removes items the shop doesn't want, approves it, and sends it to the supplier. The shop works mainly with three suppliers. The number of items on an order varies every time.

## Tasks

### Start an order (cashier or manager)

1. Click **New purchase order**.
2. Add items in any of three ways:
   - **Search products you already stock**: type at least two letters and click the product. If it's already on another open order, you'll see "*N* on order" beside it.
   - **Choose from low stock**: shows everything at or below its reorder level, with "In stock *N* · reorder at *N*" and how much is already on order. Click a row (or tick it) to select it; the quantity starts at what would bring it back to its reorder level, after counting what's already on order. Adjust it, then click **Add *N* selected**. **Select all** and **Clear** work on the whole list.
   - **Not in your products yet?** Type the **New item name**, optionally a **Manufacturer** and a note, set the quantity and click **Add item**. If the name matches a product you already have, it's added as that product instead. Items added this way show a **New product** tag until they're registered when they arrive.
3. For any item, click **+ Add note** to add details such as brand, strength or pack size.
4. Change quantities with the − and + buttons, or click **Remove** to take an item off.
5. Optionally choose the **Supplier** (you can leave it until the delivery arrives) and add **Additional notes** such as delivery instructions or payment terms.

### Save and submit (cashier)

- **Save as draft** keeps it so you can come back to it. It appears under **Drafts & submitted**, where everyone who writes orders can see it. The card says who started it.
- Before starting a new order, look under **Drafts & submitted**: a colleague may already have one for the same supplier. Open it with **Edit** and add to it.
- **Save and submit for approval** sends it to a manager. A draft saved earlier, by you or a colleague, can be submitted from its card with **Submit for approval**.
- Once submitted you can't edit it; the card says "Submitted. A manager will review it. To change it, pull it back to a draft first." Click **Pull back to draft** and confirm to make it a draft again, then edit and submit it. Once a manager has approved it, only a manager can change it.

### Check and approve (manager)

1. Open the **Needs approval** tab. It lists drafts still being written and orders submitted to you.
2. Click **Edit** to check the order: change quantities, remove items you don't want, add anything missing.
3. Click **Save and approve**, or **Approve** on the card. You'll see "approved. It is now open: export the PDF to send it, then receive against it."
4. To turn an order down, click **Reject**, choose a reason (or **Other** with your own words) and click **Yes, reject**.

Orders a manager creates are approved straight away; they don't need a second approval.

### Send it to the supplier (manager)

1. On the **Waiting for stock** tab, click **PDF** on the order's card (or in **View**).
2. Send the downloaded file to the supplier on WhatsApp, or whichever way they prefer.

The PDF shows the order number (for example PO-00012), the supplier, the date, any notes and each item with its quantity and notes. Drafts are stamped DRAFT, so a printed copy can't be mistaken for an approved order.

### Receive the delivery (manager)

1. On the order's card, click **Receive**. This opens **Receive Items** with the order loaded: "Receiving against PO-*NNNNN*".
2. Quantities are filled in with what's still outstanding. Change them to what actually arrived, and remove anything that didn't come; it stays outstanding on the order.
   If the supplier sent **more than was ordered** (bonus stock, a different pack size), enter the full amount. When you press **Receive Items**, a box lists each item that is over ("14 arriving, 10 outstanding (4 more)"). Choose **Receive anyway** to record it all, or **Go back** to change it. There is no limit; the whole delivery goes into stock. Before the box appears the screen re-reads the order, so if someone else already received that item it says so. Extras for an item whose line is already complete (or for an order that is fully received) can't be added to it; receive them as a normal delivery without an order. If you later edit an order that got extra, its ordered quantity stays as it was.
3. Items marked "Not in your products yet" must be registered first: click **Create product**, or **Link existing product** and pick it in the search.
4. Finish the receipt as usual (supplier, expiry dates, cost). If the delivery is from a different supplier than the one on the order, you'll see a note saying the delivery will be recorded as coming from them.

### Enter a delivery yourself and relate it to an order

Use this when only part of an order arrived, or the delivery is mixed: nothing is filled in for you. Anyone who can receive items can do this.

1. Open **Receive Items** and click **New Receipt**.
2. Under the supplier, choose the order in **Related purchase order (optional)**. Only approved orders still waiting for stock are listed; those from the supplier you typed come first. If the supplier is empty, it is filled in from the order. You can also choose the order after entering the items.
3. Add the products that arrived and type their quantities. An item waiting on the order shows "PO-*NNNNN* · *N* outstanding" and counts as received against it. Any other item says it goes into stock only.
4. If the same product came with two expiry dates, add it twice; both rows count towards the order.
5. For an ordered item that wasn't a product yet, click **Create product**, or **Link existing product** and then pick it in the search or click "This is *item*" on a row you already entered. A product that already has its own line on the order can't be linked to a second one.
6. Click **Receive Items**. Whatever you didn't enter stays outstanding on the order.

Changing the related order, or setting it back to **None**, keeps the items and quantities you entered.

### When the supplier can't deliver everything (manager)

- **Move outstanding** sends the undelivered quantities to a different supplier. Choose the new supplier and a reason, then click **Move outstanding**. The original order is closed with what it received, and a new order is created for the rest.
- **Close order** stops waiting for the remaining units ("Stop waiting for the remaining *N* units?"). An order with nothing received shows **Cancel order** instead. Both need a reason.

### Pull an approved order back to a draft (manager)

Use this when an approved order needs changing before anything has arrived, or so it can be merged into another order.

1. On the open order, click **Pull back to draft**. The button shows only to managers, and only while nothing has been received against the order.
2. Confirm. The order becomes a draft and its approval is cleared: it can't be received against until it is approved again. If you already sent it to the supplier, tell them it has changed.

### Merge two orders (manager)

Use this when two orders cover the same need: a new draft started while another order was still waiting (for example after **Move outstanding** has created an order that hasn't been sent yet), or two approved orders that should go out as one. It puts the two together so you send one order.

1. On the open order you want to keep, click **Merge another order in**. The button shows only on an order that is open and has nothing received yet, and only while there is a draft, or another open order with nothing received, to merge.
2. Choose the order to merge. The list marks each one "draft" or "approved". A preview lists each item: added from the other order, raised to its quantity, or kept as it is.
3. Click **Merge**, then confirm.

What happens: if both orders list the same item, the **higher** quantity is kept (the two are not added together). Items only on the other order are added. The notes of both orders are kept. The order keeps its own supplier; if the other order names a different one, the screen warns you first.

Only a manager can do this, because it takes an approved order back to a draft. The draft being merged can be anyone's. The kept order then **goes back to a draft** and has to be approved again before it is sent. The order you merged in is closed. Activity on both orders records the merge. If either order was changed by someone else while you were choosing, you'll be told and nothing is merged.

### Look at an order

Click **View** for the full list of items with Ordered, Received and Outstanding, filters for **All**, **Outstanding** and **Complete**, and a search box. **Activity** shows who did what and when, including reasons.

## What happens next

- **Approving** moves the order to **Waiting for stock**. Nothing changes in stock yet.
- **Receiving** adds the stock to your products straight away and updates the order's progress bar ("*N* of *N* units received"). The order shows as **partial** until everything arrives, then **received** and moves to **Completed**. A line that got more than ordered counts as complete and shows "+*N* extra"; the extra never hides something still missing on another line.
- Items ordered but not delivered show as "on order" when anyone builds the next order, so the same thing isn't ordered twice by mistake.
- **Closing** or **moving** keeps everything already received; only the outstanding part is dropped or moved.
- Every step (created, edited, submitted, pulled back, approved, rejected, received, closed, moved) is recorded with who did it and when.

## Rules and limits

- An order needs at least one item, and each quantity must be a whole number of at least 1.
- The same product can't be on one order twice.
- Very large orders (any item at 100,000 or more, or more than 200 items) ask "This is a very large order" before saving, so an extra zero doesn't slip through.
- Once some of an item has been received, its quantity can't go below what arrived, and it can't be removed.
- Closing, cancelling, rejecting and moving all need a reason.
- Only approved orders can be received against. Drafts and submitted orders can't.
- A cashier can change any draft, whoever started it, but not a submitted order until it is pulled back to a draft, and never an approved one. If two people have the same draft open, the second to save is told "This order was changed by someone else" and reloads the latest.
- Notes on an order are limited to 1,000 characters, and notes on an item to 500.

## When something goes wrong

| You see | What it means | What to do |
|---|---|---|
| "This order was changed by someone else (or received against) since you opened it. Your edits were not saved." | Someone saved or received on the same order while you had it open. | Click **Reload latest**, then make your changes again. |
| "*Item* is already on this order." | You tried to add a product twice. | Change the quantity on the existing line instead. |
| "*Item*: *N* already received, so the quantity cannot be lower." | You lowered a quantity below what has already arrived. | Set it to at least that amount, or close the order if the rest won't come. |
| "Could not load purchase orders." | The app couldn't reach the server. | Check the connection and click **Retry**. |
| "Discard your changes?" | You're leaving the editor with unsaved changes. | **Keep editing**, or **Discard changes** if you meant to leave. |

## Questions people ask

**I submitted the wrong quantities. Can I fix them?** Yes, until a manager approves it: click **Pull back to draft** on the card, fix the quantities and submit again. The pull back and the second submit are both in the order's activity. If it is already approved, ask a manager: while nothing has been received against it, a manager can pull it back to a draft too.

**Can I send the order to the supplier before it's approved?** A draft's PDF is stamped DRAFT. Wait for approval, then send the approved PDF.

**Can I see other people's orders?** Yes. Cashiers and managers see everyone's orders, drafts included.

## Related

- Receive Items: recording deliveries, including against an order
- Low Stock: what's at or below its reorder level
- Products: registering new items when they arrive

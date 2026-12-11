# Product import: staff guide

## What it's for

Product import loads a whole product list, with prices, extra price options and opening stock, from one spreadsheet instead of adding each product by hand. It's how a new shop gets its stock list into the app on the first day, and how a shop adds a large delivery of new lines later.

## Who can use it

| Role | Can do |
|---|---|
| Manager, Admin | Download the template, check a spreadsheet and import it |
| Cashier | Can't see the page or the button |

Anyone whose role has the "edit inventory" permission can import.

## Where to find it

In the sidebar, open **Inventory**, then **Products**, and press **Import products** at the top right.

## Tasks

### Fill in the spreadsheet

1. On **Import products**, press **Download template**. It opens as a spreadsheet with the columns the app reads and one example row.
2. Replace the example with your products, one per row. Keep the first row of column names.
3. Fill in **name**, **category**, **cost_price** and **selling_price** for every product. The other columns are optional:
   - **barcode**, **manufacturer**, **reorder_level**.
   - **opening_quantity**: how many single units you have on the shelf now. Leave it empty or 0 for none.
   - **expiry_date**: the expiry of that opening stock, for example 2027-06-30 or 30/06/2027.
   - Up to three extra price options, such as a card or a pack: **option_1_name**, **option_1_quantity** (how many single units it holds) and **option_1_price**, then the same for option 2 and 3.
4. Save it as Excel (.xlsx) or as CSV. Only the first sheet of an Excel file is read.

### Check and import

1. On **Import products**, press **Choose file** and pick your spreadsheet. The app checks every row straight away. Nothing is saved yet.
2. Read the three counts at the top: **New products**, **Already in the shop** and **Rows with problems**, and the table below them. Rows with problems are listed first, with the column and what is wrong.
3. If there are problems, press **Download problems** to get the list as a spreadsheet, fix the rows in your file and save it. Then press **Choose the fixed file** and pick it again: the browser won't send a file that changed since you chose it.
4. When no row has a problem, press **Import N products**. The box that opens repeats what will happen. Press **Import** to save.

**You'll see:** "Imported 120 products. 4 already in the shop were skipped. Opening stock is in Received items history." with a link back to Products.

## What happens next

- The new products show on **Products** straight away and can be sold at once, at the selling price in the sheet, with any extra price options.
- Categories that don't exist yet are created. The check lists them as **New categories** before you import.
- Opening stock goes in as one delivery from the supplier "Opening stock (import)", so it shows in **Received items history** and counts in stock, low-stock and expiry lists like any other delivery.
- The import is recorded with your name, the file name and the counts.

## Rules and limits

- A file can be up to 5 MB and 5,000 products. Split a bigger list into several files.
- Column names can be in any order and any case ("Cost Price" works for cost_price). Columns the app doesn't use are listed and ignored.
- Prices are in naira and may be written with ₦, NGN or commas between thousands, for example ₦1,250.50. A CSV saved with semicolons between columns may use a comma before the kobo (1250,50), as Excel writes it there. A number whose comma or point could mean kobo or thousands, such as 250,5 in an ordinary CSV or 1,250 in a semicolon one, is a problem to fix, never a guess. The same goes for quantities.
- Quantities and the reorder level are whole numbers from 0 to 1,000,000. An option holds at least 1 unit.
- An expiry date can't be in the past. It's only read when the row has an opening quantity.
- A product whose barcode or name (ignoring capitals and extra spaces) is already in the shop is skipped and never changed. To change prices of existing products, edit them on **Products**.
- Two rows with the same name or the same barcode are both a problem; keep one.
- An import is all or nothing: if any row has a problem, nothing is saved.
- Pressing Import again for the same file, for example after a dropped connection, never saves it twice.

## When something goes wrong

| You see | What it means | What to do |
|---|---|---|
| "Required." under a column | A required cell is empty. | Fill it in. |
| "Not an amount in naira." | A price has letters or other characters. | Type the price as a number, for example 1250.50. |
| "Unclear number: write it without thousands separators, with a point before any decimals, e.g. 1250.50." | A comma or point in the number could mean kobo or thousands. | Write it plainly, for example 1250.50 or 1000. |
| "The file couldn't be sent. If you changed it since choosing it, choose it again; …" | You saved the file again after choosing it. | Press **Choose the fixed file** and pick it again. |
| "Not a date. Use YYYY-MM-DD, e.g. 2027-06-30." | The expiry isn't a date the app understands. | Use 2027-06-30 or 30/06/2027. |
| "This date has passed." | The expiry date is in the past. | Correct it, or leave the stock out. |
| "Same name as line 12." (or barcode) | Two rows describe the same product. | Keep one row. |
| "A product with this name is already in the shop." | Shown as Skipped, not a problem. | Nothing, unless it's a different product: then give it a different name. |
| "The file has no cost_price column. Download the template to see the columns it needs." | A required column is missing or named differently. | Rename the column to match the template. |
| "The file isn't a CSV saved as UTF-8. …" | The CSV was saved in an older format, which can garble ₦ and accented names. | In Excel choose **Save As**, then **CSV UTF-8**, or save as .xlsx. |
| "This is an old Excel file (.xls). …" | The app reads .xlsx and CSV only. | Open it in Excel and save it as .xlsx. |
| "The file is larger than 5 MB." or "The file has more than 5000 products." | The file is too big for one import. | Split it into smaller files and import each. |
| "Every product in the file is already in the shop. Nothing to import." | Everything in the file was imported before. | Nothing to do. |
| "Some rows have problems now, so nothing was saved." | Someone added one of the products while you were checking. | Close the box, read the table and fix the file. |

## Questions people ask

**Can I update prices of products I already have?** Not from a spreadsheet yet. Products already in the shop are skipped so a wrong column can't change every price at once. Edit prices on **Products**.

**Can I record batch numbers?** Not yet: the app doesn't keep batch numbers for deliveries either.

**What if the connection drops while importing?** Press **Import** again. The app recognises the same file and won't save it twice.

## Related

- Products, Receive items and Received items history (inventory)
- Stock adjustments, for correcting opening stock after the import

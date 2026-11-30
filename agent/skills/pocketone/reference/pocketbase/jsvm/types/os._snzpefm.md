Source: https://pocketbase.io/jsvm/types/os._snzpefm.html

# Type alias _snzpefm

```ts
_snzpefm: noWriteTo & os.File
```

fileWithoutWriteTo implements all the methods of *File other than WriteTo. This is used to permit WriteTo to call io.Copy without leading to a recursive call to WriteTo.

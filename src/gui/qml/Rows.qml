import QtQuick

// The keys of a list, for a view that keeps its place, and what is open in it, when
// the list changes. A row finds the rest by its index.
ListModel {
    function follow(keys) {
        keys.forEach((k, i) => {
            while (i < count && get(i).key !== k && keys.indexOf(get(i).key) < 0)
                remove(i)
            if (i >= count || get(i).key !== k)
                insert(i, { key: k })
        })
        if (count > keys.length)
            remove(keys.length, count - keys.length)
    }
}

import sys

if __name__ == "__main__":
    if len(sys.argv) >= 2 and sys.argv[1] == "--selftest":
        from photofinder.selftest import run

        sys.exit(run(sys.argv[2] if len(sys.argv) > 2 else "selftest.txt"))
    from photofinder.gui import main

    main()
